package lambda

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/bezmoradi/proctor/protocol"
	"github.com/bezmoradi/proctor/protocol/duration"
	"github.com/bezmoradi/proctor/protocol/onejson"
)

const (
	TimedOutType  = "Sandbox.Timedout"
	UnhandledType = "Unhandled"
	messageBytes  = 1024
)

var timedOutRE = regexp.MustCompile(`^Task timed out after [0-9.]+ seconds$`)

var errorKeys = map[string]bool{"errorType": true, "errorMessage": true, "trace": true, "stackTrace": true, "requestId": true, "cause": true}

type slot struct {
	ch     chan struct{}
	mu     sync.Mutex
	what   string
	since  time.Time
	gaveUp bool
}

func newSlot() *slot {
	return &slot{ch: make(chan struct{}, 1)}
}

func (s *slot) take(ctx context.Context, what string, now func() time.Time) error {
	select {
	case s.ch <- struct{}{}:
		s.hold(what, now())
		return nil
	default:
	}
	select {
	case s.ch <- struct{}{}:
		s.hold(what, now())
		return nil
	case <-ctx.Done():
		s.mu.Lock()
		defer s.mu.Unlock()
		why := "is still running an invocation"
		if s.gaveUp {
			why = "is still running the invocation of an earlier step that gave up waiting for it"
		}
		return protocol.Errorf(protocol.CauseTimeout, "%s: the function's emulator %s (%s, started %s ago), and the step's deadline came first. The Runtime Interface Emulator runs one invocation at a time and stops when it gets a second, so the driver sends the next one only once the last has ended; give the earlier step a timeout above the function's own, and set the function's timeout in the policy (functions.<alias>.timeout) to bound the wait",
			BusyRule, why, s.what, duration.Format(time.Since(s.since).Round(100*time.Millisecond)))
	}
}

func (s *slot) hold(what string, at time.Time) {
	s.mu.Lock()
	s.what, s.since, s.gaveUp = what, at, false
	s.mu.Unlock()
}

func (s *slot) abandon() {
	s.mu.Lock()
	s.gaveUp = true
	s.mu.Unlock()
}

func (s *slot) free() {
	<-s.ch
}

type invocation struct {
	status int
	header http.Header
	sent   []byte
	raw    []byte
	json   bool
	value  any
	err    map[string]any
}

type outcome struct {
	inv invocation
	err error
}

func (d *Driver) Call(ctx context.Context, p protocol.CallParams) (protocol.CallResult, error) {
	start := d.now()
	switch p.Op {
	case OpInvoke:
		var a invokeArgs
		if err := protocol.Decode(p.Args, &a); err != nil {
			return protocol.CallResult{}, protocol.Errorf(protocol.CauseInvalidRequest, "%s: the arguments can't be read: %v", ArgRule, err)
		}
		event := a.Event
		if event == nil {
			event = map[string]any{}
		}
		inv, err := d.invoke(ctx, a.Function, event, "lambda.invoke on "+a.Function)
		if err != nil {
			return protocol.CallResult{}, err
		}
		fact := map[string]any{"status": inv.status}
		summary := fmt.Sprintf("invoked %s: %d", a.Function, inv.status)
		switch {
		case inv.err != nil:
			fact["error"] = inv.err
			summary += fmt.Sprintf(", function error %s", inv.err["type"])
			if inv.err["type"] == TimedOutType {
				summary += ": it ran past its own timeout"
			}
		case inv.json:
			fact["result"] = inv.value
		default:
			fact["result_text"] = string(inv.raw)
			summary += ", a result that isn't JSON"
		}
		return protocol.CallResult{Fact: fact, Evidence: protocol.Evidence{
			Summary:         summary,
			RequestExcerpt:  excerpt(inv.sent),
			ResponseExcerpt: excerpt(inv.raw),
			DurationMS:      d.now().Sub(start).Milliseconds(),
		}}, nil
	case OpURL:
		var a urlArgs
		if err := protocol.Decode(p.Args, &a); err != nil {
			return protocol.CallResult{}, protocol.Errorf(protocol.CauseInvalidRequest, "%s: the arguments can't be read: %v", ArgRule, err)
		}
		if a.Method == "" {
			a.Method = http.MethodGet
		}
		event, err := d.urlEvent(a, p.Credential)
		if err != nil {
			return protocol.CallResult{}, err
		}
		inv, err := d.invoke(ctx, a.Function, event, "lambda.url "+a.Method+" "+a.Path+" on "+a.Function)
		if err != nil {
			return protocol.CallResult{}, err
		}
		fact, err := urlResponse(inv, a.Method)
		if err != nil {
			return protocol.CallResult{}, err
		}
		summary := fmt.Sprintf("%s %s on %s's Function URL: %v", a.Method, a.Path, a.Function, fact["status"])
		if inv.err != nil {
			summary += fmt.Sprintf(", function error %s", inv.err["type"])
		}
		return protocol.CallResult{Fact: fact, Evidence: protocol.Evidence{
			Summary:         summary,
			RequestExcerpt:  excerpt(inv.sent),
			ResponseExcerpt: excerpt(inv.raw),
			DurationMS:      d.now().Sub(start).Milliseconds(),
		}}, nil
	}
	return protocol.CallResult{}, protocol.Errorf(protocol.CauseInvalidRequest, "the lambda driver has no operation %q; it has %s and %s", p.Op, OpInvoke, OpURL)
}

func (d *Driver) invoke(ctx context.Context, alias string, event any, what string) (invocation, error) {
	e, ok := d.endpoints[alias]
	if !ok {
		return invocation{}, protocol.Errorf(protocol.CauseNotConfigured, "function %q has no endpoint in the binding", alias)
	}
	body, err := json.Marshal(event)
	if err != nil {
		return invocation{}, protocol.Errorf(protocol.CauseInvalidRequest, "%s: the event can't be written as JSON: %v", ArgRule, err)
	}
	if len(body) > MaxEvent {
		return invocation{}, protocol.Errorf(protocol.CauseInvalidRequest, "%s: the event is %d bytes, over the 6 MiB (%d bytes) a synchronous invocation takes; send a smaller event", ArgRule, len(body), MaxEvent)
	}
	if err := e.slot.take(ctx, what, d.now); err != nil {
		return invocation{}, err
	}
	wait := unboundedWait
	if f := d.policy.Functions[alias]; f != nil && f.timeout > 0 {
		wait = f.timeout + AnswerMargin
	}
	done := make(chan outcome, 1)
	go func() {
		defer e.slot.free()
		rctx, cancel := context.WithTimeout(context.Background(), wait)
		defer cancel()
		inv, err := d.send(rctx, e, body)
		done <- outcome{inv: inv, err: err}
	}()
	select {
	case o := <-done:
		if o.err != nil {
			return invocation{}, o.err
		}
		return o.inv, nil
	case <-ctx.Done():
		e.slot.abandon()
		return invocation{}, protocol.Errorf(protocol.CauseTimeout, "invoking %s: no answer before the step's deadline. The function keeps running until it ends or reaches its own timeout, and the driver sends it nothing else until then", alias)
	}
}

func (d *Driver) send(ctx context.Context, e *endpoint, body []byte) (invocation, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, e.invoke, bytes.NewReader(body))
	if err != nil {
		return invocation{}, protocol.Errorf(protocol.CauseInvalidRequest, "%v", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "proctor-driver-lambda/"+Version)
	res, err := d.client.Do(req)
	if err != nil {
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return invocation{}, protocol.Errorf(protocol.CauseTimeout, "invoking %s: no answer within the function's timeout and %s", e.alias, duration.Format(AnswerMargin))
		}
		return invocation{}, protocol.Errorf(protocol.CauseUnreachable, "invoking %s at %s: %v", e.alias, e.addr, err)
	}
	defer func() { _ = res.Body.Close() }()
	raw, err := io.ReadAll(io.LimitReader(res.Body, MaxPayload+1))
	if err != nil {
		return invocation{}, protocol.Errorf(protocol.CauseUnreadableResponse, "invoking %s: the answer can't be read: %v", e.alias, err)
	}
	if len(raw) > MaxPayload {
		return invocation{}, protocol.Errorf(protocol.CauseResponseTooLarge, "invoking %s: the answer is over %d bytes, above Lambda's own 6 MiB limit", e.alias, MaxPayload)
	}
	inv := invocation{status: res.StatusCode, header: res.Header, sent: body, raw: raw}
	if v, reason := strictJSON(raw); reason == "" {
		inv.json, inv.value = true, v
	}
	inv.err = functionError(inv)
	return inv, nil
}

func functionError(inv invocation) map[string]any {
	text := strings.TrimSpace(string(inv.raw))
	if !inv.json && timedOutRE.MatchString(text) {
		return map[string]any{"type": TimedOutType, "message": text}
	}
	obj, isObject := inv.value.(map[string]any)
	typ, typeIsText := obj["errorType"].(string)
	msg, msgIsText := obj["errorMessage"].(string)
	shaped := isObject && typeIsText && msgIsText
	for k := range obj {
		if !errorKeys[k] {
			shaped = false
		}
	}
	flagged := inv.status != http.StatusOK || inv.header.Get("X-Amz-Function-Error") != ""
	switch {
	case shaped:
		if typ == "" {
			typ = UnhandledType
		}
		return map[string]any{"type": typ, "message": msg}
	case flagged:
		if len(text) > messageBytes {
			text = text[:messageBytes] + "..."
		}
		return map[string]any{"type": UnhandledType, "message": text}
	}
	return nil
}

func strictJSON(b []byte) (any, string) {
	if len(bytes.TrimSpace(b)) == 0 {
		return nil, "the text is empty"
	}
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.UseNumber()
	v, err := readValue(dec)
	if err != nil {
		return nil, err.Error()
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return nil, "trailing data after the JSON value"
	}
	if at, why := onejson.NotText(b); why != "" {
		return nil, fmt.Sprintf("%s at byte %d", why, at)
	}
	return v, ""
}

func readValue(dec *json.Decoder) (any, error) {
	tok, err := dec.Token()
	if err != nil {
		return nil, err
	}
	delim, isDelim := tok.(json.Delim)
	if !isDelim {
		return tok, nil
	}
	switch delim {
	case '{':
		obj := map[string]any{}
		for dec.More() {
			kt, err := dec.Token()
			if err != nil {
				return nil, err
			}
			k, _ := kt.(string)
			if _, dup := obj[k]; dup {
				return nil, fmt.Errorf("duplicate key %q", k)
			}
			v, err := readValue(dec)
			if err != nil {
				return nil, err
			}
			obj[k] = v
		}
		_, err := dec.Token()
		return obj, err
	case '[':
		arr := []any{}
		for dec.More() {
			v, err := readValue(dec)
			if err != nil {
				return nil, err
			}
			arr = append(arr, v)
		}
		_, err := dec.Token()
		return arr, err
	}
	return nil, fmt.Errorf("unexpected %v", delim)
}

func excerpt(b []byte) string {
	if len(b) <= ExcerptBytes {
		return string(b)
	}
	return string(b[:ExcerptBytes]) + fmt.Sprintf("... (%d bytes)", len(b))
}
