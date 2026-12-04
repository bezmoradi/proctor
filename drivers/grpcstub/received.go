package grpcstub

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/bezmoradi/proctor/protocol"
	"github.com/bezmoradi/proctor/protocol/refs"
	"github.com/bezmoradi/proctor/protocol/schema"
)

var stringLists = map[string]any{"type": "object", "additionalProperties": map[string]any{"type": "array", "items": map[string]any{"type": "string"}}}

var ReceivedArgsSchema = map[string]any{
	"type": "object",
	"properties": map[string]any{
		"method":  map[string]any{"type": "string"},
		"message": map[string]any{"type": "object"},
		"after":   map[string]any{"type": []string{"integer", "string"}, "minimum": 0},
	},
	"additionalProperties": false,
}

var callSchema = map[string]any{
	"type": "object",
	"properties": map[string]any{
		"seq":               map[string]any{"type": "integer", "minimum": 1},
		"at":                map[string]any{"type": "string"},
		"route":             map[string]any{"type": "string"},
		"method":            map[string]any{"type": "string"},
		"tls":               map[string]any{"type": "boolean"},
		"metadata":          stringLists,
		"message":           true,
		"message_text":      map[string]any{"type": "string"},
		"message_truncated": map[string]any{"type": "boolean"},
		"message_invalid":   map[string]any{"type": "string"},
		"message_bytes":     map[string]any{"type": "integer", "minimum": 0},
		"unknown_fields":    map[string]any{"type": "boolean"},
		"code":              map[string]any{"type": "string"},
		"sent":              map[string]any{"type": "integer", "minimum": 0},
		"fault":             map[string]any{"type": "boolean"},
	},
	"required":             []string{"seq", "at", "route", "method", "tls", "metadata", "message", "message_truncated", "message_bytes", "unknown_fields", "code", "sent", "fault"},
	"additionalProperties": false,
}

var ReceivedFactSchema = map[string]any{
	"type": "object",
	"properties": map[string]any{
		"count":           map[string]any{"type": "integer", "minimum": 0},
		"calls":           map[string]any{"type": "array", "items": callSchema},
		"unmatched":       map[string]any{"type": "integer", "minimum": 0},
		"last_seq":        map[string]any{"type": "integer", "minimum": 0},
		"overflow":        map[string]any{"type": "boolean"},
		"overflow_reason": map[string]any{"type": "string"},
	},
	"required":             []string{"count", "calls", "unmatched", "last_seq", "overflow"},
	"additionalProperties": false,
}

func validateReceived(p protocol.ValidateParams) protocol.ValidateResult {
	yes := true
	r := protocol.ValidateResult{Kind: protocol.KindObserve, StateCheck: &yes, Targets: []string{MethodsTarget}}
	pr := problems{&r}
	if p.Setup {
		pr.add("FIX-03", "$.do", "reading the sim's call log is a verification step; setup goes through the application, so move this read into a scenario's steps")
	}
	if p.Args != nil {
		if _, ok := p.Args.(map[string]any); !ok {
			pr.add("EXE-01", "$.with", "with must be an object with optional method, message and after")
			return r
		}
	}
	for _, msg := range schema.Check(ReceivedArgsSchema, argsOrEmpty(p.Args), schema.AllowRefs) {
		pr.add("EXE-01", "$.with", "%s", msg)
	}
	m, _ := p.Args.(map[string]any)
	method, hasMethod := m["method"].(string)
	if hasMethod && checkMethod(pr, "GRPCSTUB-01", "$.with.method", method, false) {
		r.Targets = []string{methodTarget(method)}
	}
	if msg, ok := m["message"]; ok {
		if !hasMethod {
			pr.add("GRPCSTUB-01", "$.with.message", "message needs method, whose request type the sim reads it as")
		}
		walkMessage(pr, "$.with.message", msg)
	}
	if v, ok := m["after"].(string); ok {
		checkRefs(pr, "GRPCSTUB-01", "$.with.after", v)
		if name, whole := refs.Whole(v); !whole || name == "run.id" {
			pr.add("EXE-01", "$.with.after", "after takes a whole number or a saved mark written as the whole value, such as \"${mark}\" saved from $.last_seq")
		}
	}
	r.Refs = refs.NamesIn(p.Args)
	return r
}

func walkMessage(pr problems, at string, v any) {
	switch x := v.(type) {
	case string:
		checkRefs(pr, "GRPCSTUB-01", at, x)
	case map[string]any:
		for _, k := range sortedNames(x) {
			if refs.Has(k) {
				pr.add("GRPCSTUB-01", at, "field name %q can't hold a reference; write the field's name", k)
			}
			walkMessage(pr, at+"."+k, x[k])
		}
	case []any:
		for i, e := range x {
			walkMessage(pr, fmt.Sprintf("%s[%d]", at, i), e)
		}
	}
}

type receivedArgs struct {
	Method  *string        `json:"method"`
	Message map[string]any `json:"message"`
	After   any            `json:"after"`
}

type receivedAnswer struct {
	LastSeq      *uint64           `json:"last_seq"`
	FirstKeptSeq uint64            `json:"first_kept_seq"`
	More         bool              `json:"more"`
	Total        int               `json:"total"`
	Unmatched    int               `json:"unmatched"`
	Recorded     int               `json:"recorded"`
	Calls        []json.RawMessage `json:"calls"`
}

func afterValue(v any) (uint64, error) {
	var s string
	switch x := v.(type) {
	case nil:
		return 0, nil
	case json.Number:
		s = x.String()
	case string:
		s = strings.TrimSpace(x)
	case float64:
		s = strconv.FormatFloat(x, 'f', -1, 64)
	default:
		return 0, fmt.Errorf("after must be a whole number, not %T", v)
	}
	n, err := strconv.ParseUint(s, 10, 64)
	if err != nil {
		return 0, fmt.Errorf("after %q must be a whole number of 0 or more, such as the last_seq a mark saved", s)
	}
	return n, nil
}

func (d *Driver) received(ctx context.Context, p protocol.CallParams) (protocol.CallResult, error) {
	start := time.Now()
	var a receivedArgs
	if p.Args != nil {
		if err := protocol.Decode(p.Args, &a); err != nil {
			return protocol.CallResult{}, protocol.Lastingf(protocol.CauseInvalidRequest, "received: %v", err)
		}
	}
	after, err := afterValue(a.After)
	if err != nil {
		return protocol.CallResult{}, protocol.Lastingf(protocol.CauseInvalidRequest, "received: %v", err)
	}
	q := url.Values{}
	var scope []string
	if a.Method != nil {
		q.Set("method", *a.Method)
		scope = append(scope, "method "+*a.Method)
	}
	if a.Message != nil {
		b, err := json.Marshal(a.Message)
		if err != nil {
			return protocol.CallResult{}, protocol.Lastingf(protocol.CauseInvalidRequest, "received: message: %v", err)
		}
		q.Set("message", string(b))
		scope = append(scope, "message "+string(b))
	}
	if a.After != nil {
		q.Set("after", strconv.FormatUint(after, 10))
		scope = append(scope, fmt.Sprintf("after %d", after))
	}
	target := ReceivedPath
	if len(q) > 0 {
		target += "?" + q.Encode()
	}
	status, body, err := d.do(ctx, http.MethodGet, target, nil)
	if err != nil {
		return protocol.CallResult{}, err
	}
	se := readSimError(body)
	switch {
	case status == http.StatusBadRequest && (se.Code == "unknown_method" || se.Code == "bad_message"):
		return protocol.CallResult{}, protocol.Lastingf(protocol.CauseInvalidRequest, "GRPCSTUB-02: %s; name a method and fields the sim's protos define, or add them there", se.Error)
	case status == http.StatusNotFound:
		return protocol.CallResult{}, protocol.Lastingf(protocol.CauseUnreadableResponse, "GET %s answered 404; the endpoint must be %s", ReceivedPath, SimName)
	case status != http.StatusOK:
		return protocol.CallResult{}, protocol.Errorf(protocol.CauseUnreadableResponse, "GET %s answered %d: %s", ReceivedPath, status, se.Error)
	}
	var ans receivedAnswer
	if err := json.Unmarshal(body, &ans); err != nil || ans.LastSeq == nil || ans.Calls == nil {
		return protocol.CallResult{}, protocol.Errorf(protocol.CauseUnreadableResponse, "GET %s: the answer is not %s's call log", ReceivedPath, SimName)
	}
	calls := make([]any, 0, len(ans.Calls))
	var cut []string
	for _, raw := range ans.Calls {
		v, err := decodeNumber(raw)
		if err != nil {
			return protocol.CallResult{}, protocol.Errorf(protocol.CauseUnreadableResponse, "GET %s: a call in the answer can't be read: %v", ReceivedPath, err)
		}
		if m, ok := v.(map[string]any); ok && m["message_truncated"] == true {
			cut = append(cut, fmt.Sprint(m["seq"]))
		}
		calls = append(calls, v)
	}
	var reasons []string
	if ans.FirstKeptSeq > 0 && after < ans.FirstKeptSeq-1 {
		reasons = append(reasons, fmt.Sprintf("calls %d to %d were dropped from the sim's log, which keeps the newest 10,000 calls and 128 MiB", after+1, ans.FirstKeptSeq-1))
	}
	if ans.More {
		reasons = append(reasons, fmt.Sprintf("%d calls are in scope, and the sim answers at most 100 (12 MiB) at once", ans.Total))
	}
	if len(cut) > 0 {
		reasons = append(reasons, fmt.Sprintf("the message of call %s was cut at 64 KiB (message_truncated)", strings.Join(cut, ", ")))
	}
	fact := map[string]any{
		"count":     len(calls),
		"calls":     calls,
		"unmatched": ans.Unmatched,
		"last_seq":  *ans.LastSeq,
		"overflow":  len(reasons) > 0,
	}
	if len(reasons) > 0 {
		fact["overflow_reason"] = strings.Join(reasons, "; ") + "; narrow the read with after, method or message"
	}
	what := "every call"
	if len(scope) > 0 {
		what = strings.Join(scope, ", ")
	}
	noun := "calls"
	if len(calls) == 1 {
		noun = "call"
	}
	summary := fmt.Sprintf("received (%s) -> %d %s of %d recorded", what, len(calls), noun, ans.Recorded)
	if ans.Unmatched > 0 {
		summary += fmt.Sprintf(", %d unmatched", ans.Unmatched)
	}
	if len(reasons) > 0 {
		summary += " (overflow)"
	}
	return protocol.CallResult{
		Fact: fact,
		Evidence: protocol.Evidence{
			Summary:        summary,
			RequestExcerpt: "GET " + target,
			DurationMS:     time.Since(start).Milliseconds(),
		},
	}, nil
}

func decodeNumber(raw []byte) (any, error) {
	dec := json.NewDecoder(strings.NewReader(string(raw)))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return nil, err
	}
	return v, nil
}
