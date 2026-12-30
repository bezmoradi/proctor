package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/bezmoradi/proctor/protocol"
	"github.com/bezmoradi/proctor/protocol/duration"
	"github.com/bezmoradi/proctor/protocol/fakerec"
	"github.com/bezmoradi/proctor/protocol/number"
	"github.com/bezmoradi/proctor/protocol/onejson"
	"github.com/bezmoradi/proctor/protocol/refs"
)

const (
	opRPC          = "rpc"
	opMessages     = "messages"
	rpcLines       = "lines"
	rpcVersion     = "2.0"
	maxRPCMessages = 1000
	maxRPCMessage  = 16 << 20
	maxRPCBytes    = 64 << 20
	maxAnswers     = 64
	minAnswerDelay = time.Millisecond
	maxAnswerDelay = time.Minute
	maxMethod      = 1 << 10
	byCLIRPC       = "cli.rpc"
)

const (
	typeRequest      = "request"
	typeNotification = "notification"
	typeResponse     = "response"
	typeInvalid      = "invalid"
)

var (
	entryFields = []string{"seq", "at", "type", "id", "method", "params", "result", "error", "answered_by", "text", "problem"}
	rpcMembers  = []string{"jsonrpc", "id", "method", "params", "result", "error"}
)

var rpcErrorSchema = map[string]any{
	"type": "object",
	"properties": map[string]any{
		"code":    map[string]any{"type": "integer"},
		"message": text,
		"data":    true,
	},
	"required":             []string{"code", "message"},
	"additionalProperties": false,
}

var rpcStructured = map[string]any{"type": []string{"object", "array"}}

var answersSchema = map[string]any{
	"type":     "array",
	"maxItems": maxAnswers,
	"items": map[string]any{
		"type": "object",
		"properties": map[string]any{
			"match": map[string]any{
				"type":                 "object",
				"properties":           map[string]any{"method": text, "params": map[string]any{"type": "object"}},
				"required":             []string{"method"},
				"additionalProperties": false,
			},
			"result": true,
			"error":  rpcErrorSchema,
			"delay":  text,
		},
		"required":             []string{"match"},
		"additionalProperties": false,
	},
}

var rpcArgsSchema = map[string]any{
	"type": "object",
	"properties": map[string]any{
		"method":   text,
		"params":   rpcStructured,
		"notify":   flag,
		"reply_to": map[string]any{"type": []string{"integer", "string"}},
		"result":   true,
		"error":    rpcErrorSchema,
	},
	"additionalProperties": false,
}

var rpcEntrySchema = map[string]any{
	"type": "object",
	"properties": map[string]any{
		"seq":         map[string]any{"type": "integer", "minimum": 1},
		"at":          text,
		"type":        map[string]any{"type": "string", "enum": []string{typeRequest, typeNotification, typeResponse, typeInvalid}},
		"id":          map[string]any{"type": []string{"number", "string", "null"}},
		"method":      text,
		"params":      rpcStructured,
		"result":      true,
		"error":       rpcErrorSchema,
		"answered_by": text,
		"text":        text,
		"problem":     text,
	},
	"required":             []string{"seq", "at", "type"},
	"additionalProperties": false,
}

var rpcFactSchema = map[string]any{
	"type": "object",
	"properties": map[string]any{
		"command":         text,
		"id":              map[string]any{"type": []string{"integer", "string"}},
		"method":          text,
		"reply_to":        map[string]any{"type": []string{"number", "string"}},
		"result":          true,
		"error":           rpcErrorSchema,
		"messages":        map[string]any{"type": "array", "items": rpcEntrySchema},
		"exited":          flag,
		"overflow":        flag,
		"overflow_reason": text,
	},
	"required":             []string{"command", "exited"},
	"additionalProperties": false,
}

var messagesArgsSchema = map[string]any{
	"type": "object",
	"properties": map[string]any{
		"after": map[string]any{"type": []string{"integer", "string"}},
		"where": map[string]any{"type": "object"},
	},
	"additionalProperties": false,
}

var messagesFactSchema = map[string]any{
	"type": "object",
	"properties": map[string]any{
		"command":          text,
		"count":            count,
		"entries":          map[string]any{"type": "array", "items": rpcEntrySchema},
		"last_seq":         count,
		"overflow":         flag,
		"overflow_reason":  text,
		"exited":           flag,
		"exit_code":        map[string]any{"type": "integer", "minimum": -1, "maximum": 255},
		"signal":           text,
		"stderr_text":      text,
		"stderr_truncated": flag,
	},
	"required":             []string{"command", "count", "entries", "last_seq", "overflow", "exited", "stderr_text", "stderr_truncated"},
	"additionalProperties": false,
}

type answerRule struct {
	method string
	params fakerec.Where
	reply  map[string]any
	delay  time.Duration
}

type problem struct {
	path   string
	text   string
	schema bool
}

func parseAnswers(raw any) ([]answerRule, []problem) {
	var probs []problem
	bad := func(path, format string, args ...any) {
		probs = append(probs, problem{path: path, text: fmt.Sprintf(format, args...)})
	}
	typed := func(path, format string, args ...any) {
		probs = append(probs, problem{path: path, text: fmt.Sprintf(format, args...), schema: true})
	}
	list, isList := raw.([]any)
	switch {
	case !isList:
		typed("$.with.answers", "answers must be a list of rules, each { match: { method, params }, result or error, delay }")
		return nil, probs
	case len(list) > maxAnswers:
		typed("$.with.answers", "answers lists %d rules; at most %d are allowed", len(list), maxAnswers)
		return nil, probs
	}
	var rules []answerRule
	for i, e := range list {
		at := fmt.Sprintf("$.with.answers[%d]", i)
		m, isObject := e.(map[string]any)
		if !isObject {
			typed(at, "a rule must be an object with match, result or error, and delay")
			continue
		}
		for _, k := range slices.Sorted(maps.Keys(m)) {
			if !slices.Contains([]string{"match", "result", "error", "delay"}, k) {
				typed(at, "a rule takes match, result, error and delay, not %q", k)
			}
		}
		rule := answerRule{reply: map[string]any{}}
		match, isObject := m["match"].(map[string]any)
		if !isObject {
			typed(at+".match", "match is required: { method, params }, the requests of the program the rule answers")
			continue
		}
		for _, k := range slices.Sorted(maps.Keys(match)) {
			if k != "method" && k != "params" {
				typed(at+".match", "match takes method and params, not %q", k)
			}
		}
		method, isText := match["method"].(string)
		switch {
		case !isText:
			typed(at+".match.method", "method must be the method name the program's request has, such as roots/list")
		case method == "":
			bad(at+".match.method", "method must be the method name the program's request has, such as roots/list")
		case refs.Has(method):
			bad(at+".match.method", "method must be written out; it can't hold ${...}")
		case len(method) > maxMethod || strings.ContainsFunc(method, unicode.IsControl):
			bad(at+".match.method", "method can't hold a control character or more than %d bytes", maxMethod)
		}
		rule.method = method
		if raw, has := match["params"]; has {
			if w, isObject := raw.(map[string]any); !isObject {
				typed(at+".match.params", "params must map paths in the request's params, such as $.name, to %s", fakerec.OpsText)
			} else if len(w) == 0 {
				bad(at+".match.params", "params must map paths in the request's params, such as $.name, to %s", fakerec.OpsText)
			} else if where, err := parseWhere(w, at+".match.params"); err != nil {
				probs = append(probs, *err)
			} else {
				rule.params = where
			}
		}
		result, hasResult := m["result"]
		errv, hasError := m["error"]
		switch {
		case hasResult == hasError:
			bad(at, "a rule answers with exactly one of result and error")
		case hasResult:
			rule.reply["result"] = result
		default:
			if e, msg := parseRPCError(errv); msg != "" {
				typed(at+".error", "%s", msg)
			} else {
				rule.reply["error"] = e
			}
		}
		if raw, has := m["delay"]; has {
			s, isText := raw.(string)
			d, err := duration.Parse(s)
			switch {
			case !isText:
				typed(at+".delay", "delay must be a duration with a unit (%s), such as 200ms, not %s", duration.Units, show(raw))
			case err != nil:
				bad(at+".delay", "delay: %v", err)
			case d < minAnswerDelay || d > maxAnswerDelay:
				bad(at+".delay", "delay must be 1ms to 1m, not %s", s)
			default:
				rule.delay = d
			}
		}
		rules = append(rules, rule)
	}
	return rules, probs
}

func parseWhere(w map[string]any, at string) (fakerec.Where, *problem) {
	for _, k := range slices.Sorted(maps.Keys(w)) {
		if inner, isObject := w[k].(map[string]any); isObject && len(inner) == 1 {
			if pat, isText := inner[fakerec.OpMatches].(string); isText && refs.Has(pat) {
				return nil, &problem{path: at + "['" + k + "']", text: "matches must be written out; a pattern can't hold ${...}"}
			}
		}
	}
	where, err := fakerec.ParseWhere(w)
	if err != nil {
		return nil, &problem{path: at, text: strings.TrimPrefix(err.Error(), "where: ")}
	}
	return where, nil
}

func parseRPCError(raw any) (map[string]any, string) {
	m, isObject := raw.(map[string]any)
	if !isObject {
		return nil, "error must be an object { code, message, data }"
	}
	for _, k := range slices.Sorted(maps.Keys(m)) {
		if k != "code" && k != "message" && k != "data" {
			return nil, fmt.Sprintf("error takes code, message and data, not %q", k)
		}
	}
	n, isNumber := m["code"].(json.Number)
	if _, err := n.Int64(); !isNumber || err != nil {
		return nil, fmt.Sprintf("error.code must be a whole number, such as -32602, not %s", show(m["code"]))
	}
	if _, isText := m["message"].(string); !isText {
		return nil, fmt.Sprintf("error.message must be text, not %s", show(m["message"]))
	}
	return m, ""
}

type rpcCall struct {
	method    string
	params    any
	hasParams bool
	notify    bool
	replyTo   any
	reply     map[string]any
}

func parseRPCCall(raw any) (rpcCall, []problem) {
	var probs []problem
	bad := func(path, format string, args ...any) {
		probs = append(probs, problem{path: path, text: fmt.Sprintf(format, args...)})
	}
	typed := func(path, format string, args ...any) {
		probs = append(probs, problem{path: path, text: fmt.Sprintf(format, args...), schema: true})
	}
	m, isObject := raw.(map[string]any)
	if !isObject {
		typed("$.with", "with must be an object: { method, params } for a request, { method, params, notify: true } for a notification, or { reply_to, result or error } to answer the program's request")
		return rpcCall{}, probs
	}
	var c rpcCall
	if replyTo, has := m["reply_to"]; has {
		for _, k := range []string{"method", "params", "notify"} {
			if _, set := m[k]; set {
				bad("$.with."+k, "%s is for a request or a notification; a reply to the program's request takes reply_to and result or error", k)
			}
		}
		switch replyTo.(type) {
		case json.Number:
		case string:
		default:
			typed("$.with.reply_to", "reply_to must be the id of the program's request, a number or a text, not %s", show(replyTo))
		}
		c.replyTo = replyTo
		result, hasResult := m["result"]
		errv, hasError := m["error"]
		c.reply = map[string]any{}
		switch {
		case hasResult == hasError:
			bad("$.with", "a reply takes exactly one of result and error")
		case hasResult:
			c.reply["result"] = result
		default:
			if e, msg := parseRPCError(errv); msg != "" {
				typed("$.with.error", "%s", msg)
			} else {
				c.reply["error"] = e
			}
		}
		return c, probs
	}
	for _, k := range []string{"result", "error"} {
		if _, set := m[k]; set {
			bad("$.with."+k, "%s is for a reply to the program's request, which names it with reply_to", k)
		}
	}
	method, isText := m["method"].(string)
	switch {
	case !isText && m["method"] != nil:
		typed("$.with.method", "method must be text, not %s", show(m["method"]))
	case method == "":
		bad("$.with.method", "method is required: the method to call, such as tools/list, or reply_to to answer the program's request")
	case len(method) > maxMethod || strings.ContainsFunc(method, unicode.IsControl):
		bad("$.with.method", "method can't hold a control character or more than %d bytes", maxMethod)
	}
	c.method = method
	if params, has := m["params"]; has {
		switch params.(type) {
		case map[string]any, []any:
		default:
			typed("$.with.params", "params must be an object or a list, as JSON-RPC 2.0 says, not %s", show(params))
		}
		c.params, c.hasParams = params, true
	}
	if raw, has := m["notify"]; has {
		notify, isFlag := raw.(bool)
		if !isFlag {
			typed("$.with.notify", "notify must be true or false, not %s", show(raw))
		}
		c.notify = notify
	}
	return c, probs
}

func problemText(probs []problem) string {
	parts := make([]string, len(probs))
	for i, p := range probs {
		parts[i] = p.path + ": " + p.text
	}
	return strings.Join(parts, "; ")
}

func (v *validation) checkRPCStart(args map[string]any, c *command, op string) {
	answers, hasAnswers := args["answers"]
	if c.RPC == "" {
		if hasAnswers && op == opStart {
			v.add(processRule, "$.with.answers", "answers is for a command with rpc: lines; command %s doesn't speak JSON-RPC", c.Name)
		}
		return
	}
	switch {
	case op != opStart:
		v.add(processRule, "$.do", "command %s speaks JSON-RPC on its stdin and stdout, so a step starts it with cli.start, sends it messages with cli.rpc and reads what it sends with cli.messages; cli.run can't run it", c.Name)
		return
	case args["stdin"] != nil || args["close_stdin"] != nil:
		v.add(processRule, "$.with", "command %s speaks JSON-RPC on its stdin, so cli.start can't write to it or close it; send it messages with cli.rpc once it runs", c.Name)
	}
	if !hasAnswers {
		return
	}
	_, probs := parseAnswers(answers)
	v.addProblems(probs)
	v.walkRefs("$.with.answers", answers)
}

func (v *validation) checkRPCCall(raw any) {
	c, probs := parseRPCCall(raw)
	v.addProblems(probs)
	if refs.Has(c.method) {
		v.add(processRule, "$.with.method", "method must be written out; it can't hold ${...}")
	}
	if m, isObject := raw.(map[string]any); isObject {
		for _, k := range []string{"params", "result", "error", "reply_to"} {
			if x, has := m[k]; has {
				v.walkRefs("$.with."+k, x)
			}
		}
	}
	v.r.Refs = refs.NamesIn(raw)
}

func (v *validation) addProblems(probs []problem) {
	for _, p := range probs {
		if !p.schema {
			v.add(processRule, p.path, "%s", p.text)
		}
	}
}

func (v *validation) checkMessagesRead(raw any) {
	v.r.Refs = refs.NamesIn(raw)
	m, isObject := raw.(map[string]any)
	if !isObject {
		return
	}
	switch a := m["after"].(type) {
	case nil, json.Number:
		if _, err := fakerec.AfterValue(a); err != nil {
			v.add(processRule, "$.with.after", "%v", err)
		}
	case string:
		if name, whole := refs.Whole(a); !whole || name == refs.RunID || refs.Computed(name) {
			v.add(processRule, "$.with.after", "after takes a whole number or a saved mark written as the whole value, such as \"${mark}\" saved from $.last_seq")
		}
	}
	w, has := m["where"]
	if !has {
		return
	}
	obj, isObject := w.(map[string]any)
	if !isObject {
		return
	}
	for _, k := range slices.Sorted(maps.Keys(obj)) {
		path, err := fakerec.ParsePath(k)
		if err != nil {
			v.add(processRule, "$.with.where['"+k+"']", "%v", err)
			continue
		}
		if head, plain := path.Head(); !plain || !slices.Contains(entryFields, head) {
			v.add(processRule, "$.with.where['"+k+"']", "where path %s names %q, which a message entry doesn't have; its fields are %s", k, head, strings.Join(entryFields, ", "))
		}
	}
	if _, p := parseWhere(obj, "$.with.where"); p != nil {
		v.add(processRule, p.path, "%s", p.text)
	}
	v.walkRefs("$.with.where", obj)
}

func (v *validation) walkRefs(at string, x any) {
	switch t := x.(type) {
	case string:
		v.refs(at, t)
	case map[string]any:
		for _, k := range slices.Sorted(maps.Keys(t)) {
			v.walkRefs(at+"."+k, t[k])
		}
	case []any:
		for i, e := range t {
			v.walkRefs(fmt.Sprintf("%s[%d]", at, i), e)
		}
	}
}

func rpcSpec(c *command, a callArgs, op string) ([]answerRule, error) {
	if c.RPC == "" {
		if a.Answers != nil {
			return nil, protocol.Lastingf(protocol.CauseInvalidRequest, "answers is for a command with rpc: lines; command %s doesn't speak JSON-RPC (%s)", c.Name, processRule)
		}
		return nil, nil
	}
	switch {
	case op != opStart:
		return nil, protocol.Lastingf(protocol.CauseInvalidRequest, "command %s speaks JSON-RPC on its stdin and stdout, so a step starts it with cli.start, sends it messages with cli.rpc and reads what it sends with cli.messages; cli.run can't run it (%s)", c.Name, processRule)
	case a.Stdin != nil || a.CloseStdin:
		return nil, protocol.Lastingf(protocol.CauseInvalidRequest, "command %s speaks JSON-RPC on its stdin, so cli.start can't write to it or close it; send it messages with cli.rpc once it runs (%s)", c.Name, processRule)
	case a.Answers == nil:
		return nil, nil
	}
	rules, probs := parseAnswers(a.Answers)
	if len(probs) > 0 {
		return nil, protocol.Lastingf(protocol.CauseInvalidRequest, "command %s: %s (%s)", c.Name, problemText(probs), processRule)
	}
	return rules, nil
}

type rpcSession struct {
	p       *process
	answers []answerRule

	mu       sync.Mutex
	entries  []map[string]any
	sizes    []int
	kept     int64
	partial  []byte
	stopped  bool
	overflow string
	nextID   int64
	pending  map[string]chan int
	waiting  map[string]int
	failed   []string
	gone     chan struct{}

	wmu sync.Mutex
}

func newRPCSession(p *process, answers []answerRule) *rpcSession {
	return &rpcSession{p: p, answers: answers, pending: map[string]chan int{}, waiting: map[string]int{}, gone: make(chan struct{})}
}

func (p *process) useRPC(r run) {
	if p.c.RPC != "" {
		p.rpc = newRPCSession(p, r.answers)
	}
}

func (p *process) stdoutSink() io.Writer {
	if p.rpc == nil {
		return p.stdout
	}
	go func() {
		<-p.stdout.done
		p.rpc.end()
	}()
	return io.MultiWriter(p.rpc, p.stdout)
}

func (s *rpcSession) Write(b []byte) (int, error) {
	n := len(b)
	s.mu.Lock()
	defer s.mu.Unlock()
	for len(b) > 0 && !s.stopped {
		i := bytes.IndexByte(b, '\n')
		if i < 0 {
			if len(s.partial)+len(b) > maxRPCMessage {
				s.stop(fmt.Sprintf("message %d is longer than %d bytes (16 MiB), the most the driver reads in one message, so it stopped reading the program's messages there", len(s.entries)+1, maxRPCMessage))
				break
			}
			s.partial = append(s.partial, b...)
			break
		}
		if len(s.partial)+i > maxRPCMessage {
			s.stop(fmt.Sprintf("message %d is longer than %d bytes (16 MiB), the most the driver reads in one message, so it stopped reading the program's messages there", len(s.entries)+1, maxRPCMessage))
			break
		}
		line := append(s.partial, b[:i]...)
		s.partial = nil
		b = b[i+1:]
		s.take(line, "")
	}
	return n, nil
}

func (s *rpcSession) end() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.stopped {
		return
	}
	if len(s.partial) > 0 {
		s.take(s.partial, "the program's output ended inside this line, before its line break, so it isn't a whole message")
		s.partial = nil
	}
	if !s.stopped {
		s.stopped = true
		close(s.gone)
	}
}

func (s *rpcSession) stop(reason string) {
	s.stopped, s.overflow, s.partial = true, reason, nil
	close(s.gone)
}

func (s *rpcSession) take(line []byte, cut string) {
	seq := len(s.entries) + 1
	switch {
	case seq > maxRPCMessages:
		s.stop(fmt.Sprintf("the program sent more than %d messages, the most the driver keeps for one process, so it stopped reading them after message %d", maxRPCMessages, maxRPCMessages))
		return
	case s.kept+int64(len(line)) > maxRPCBytes:
		s.stop(fmt.Sprintf("message %d would take the program's messages past %d bytes (64 MiB), the most the driver keeps for one process, so it stopped reading them there", seq, maxRPCBytes))
		return
	}
	var rec map[string]any
	if cut != "" {
		rec = invalidEntry(line, cut)
	} else {
		rec = classify(line)
	}
	switch rec["type"] {
	case typeRequest:
		key, _ := idKey(rec["id"])
		if earlier, open := s.waiting[key]; open {
			rec = invalidEntry(line, fmt.Sprintf("its id is the id of message %d, a request that hasn't been answered yet; a request's id must differ from those of the requests still waiting", earlier+1))
			break
		}
		if i, rule := s.answerFor(rec); rule != nil {
			rec["answered_by"] = fmt.Sprintf("answers[%d]", i)
			reply := map[string]any{"id": rec["id"]}
			maps.Copy(reply, rule.reply)
			go s.answer(seq, rule.delay, reply)
			break
		}
		s.waiting[key] = seq - 1
	case typeResponse:
		if key, ok := idKey(rec["id"]); ok {
			if ch, waits := s.pending[key]; waits {
				ch <- seq
				delete(s.pending, key)
			}
		}
	}
	rec["seq"] = json.Number(strconv.Itoa(seq))
	rec["at"] = time.Now().UTC().Format(time.RFC3339Nano)
	size := jsonSize(rec)
	s.entries = append(s.entries, rec)
	s.sizes = append(s.sizes, size)
	s.kept += int64(len(line))
}

func (s *rpcSession) answerFor(rec map[string]any) (int, *answerRule) {
	for i := range s.answers {
		r := &s.answers[i]
		if r.method != rec["method"] {
			continue
		}
		if len(r.params) > 0 && !r.params.Holds(rec["params"]) {
			continue
		}
		return i, r
	}
	return 0, nil
}

func (s *rpcSession) answer(seq int, delay time.Duration, reply map[string]any) {
	if delay > 0 {
		t := time.NewTimer(delay)
		defer t.Stop()
		select {
		case <-t.C:
		case <-s.p.waited:
			return
		case <-s.p.stopped:
			return
		}
	}
	if _, err := s.send(context.Background(), reply); err != nil {
		s.mu.Lock()
		s.failed = append(s.failed, fmt.Sprintf("writing the answer to message %d failed: %v", seq, err))
		s.mu.Unlock()
	}
}

var errStdinClosed = errors.New("its stdin is closed, by a cli.stdin with close: true or because the scenario ended")

func (s *rpcSession) send(ctx context.Context, msg map[string]any) (string, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(rpcOrdered(msg)); err != nil {
		return "", err
	}
	line := buf.String()
	done := make(chan error, 1)
	go func() {
		s.wmu.Lock()
		defer s.wmu.Unlock()
		s.p.inMu.Lock()
		closed, in := s.p.inClosed, s.p.in
		s.p.inMu.Unlock()
		if closed {
			done <- errStdinClosed
			return
		}
		_, err := io.WriteString(in, line)
		done <- err
	}()
	select {
	case err := <-done:
		return strings.TrimSuffix(line, "\n"), err
	case <-ctx.Done():
		select {
		case err := <-done:
			return strings.TrimSuffix(line, "\n"), err
		default:
		}
		return strings.TrimSuffix(line, "\n"), ctx.Err()
	}
}

type rpcMessage struct {
	JSONRPC string `json:"jsonrpc"`
	ID      any    `json:"id,omitempty"`
	Method  string `json:"method,omitempty"`
	Params  any    `json:"params,omitempty"`
	Result  any    `json:"result,omitempty"`
	Error   any    `json:"error,omitempty"`
}

func rpcOrdered(msg map[string]any) any {
	out := rpcMessage{JSONRPC: rpcVersion, ID: msg["id"], Params: msg["params"], Error: msg["error"]}
	out.Method, _ = msg["method"].(string)
	if r, has := msg["result"]; has {
		if r == nil {
			return struct {
				JSONRPC string `json:"jsonrpc"`
				ID      any    `json:"id"`
				Result  any    `json:"result"`
			}{rpcVersion, msg["id"], nil}
		}
		out.Result = r
	}
	return out
}

func invalidEntry(line []byte, why string) map[string]any {
	return map[string]any{"type": typeInvalid, "text": strings.ToValidUTF8(string(line), "\uFFFD"), "problem": why}
}

func classify(line []byte) map[string]any {
	if len(bytes.TrimSpace(line)) == 0 {
		return invalidEntry(line, "an empty line, where a message was expected")
	}
	v, err := onejson.Decode(line)
	if err != nil {
		return invalidEntry(line, "the line isn't one JSON value: "+err.Error())
	}
	m, isObject := v.(map[string]any)
	switch {
	case !isObject:
		if _, isList := v.([]any); isList {
			return invalidEntry(line, "a JSON list, a batch, which the driver doesn't read; send each message on a line of its own")
		}
		return invalidEntry(line, "a JSON-RPC message is a JSON object")
	case m["jsonrpc"] != rpcVersion:
		return invalidEntry(line, `its jsonrpc isn't "2.0"`)
	}
	for _, k := range slices.Sorted(maps.Keys(m)) {
		if !slices.Contains(rpcMembers, k) {
			return invalidEntry(line, fmt.Sprintf("it has a member %q, which JSON-RPC 2.0 doesn't define", k))
		}
	}
	rawID, hasID := m["id"]
	_, hasResult := m["result"]
	errv, hasError := m["error"]
	if method, hasMethod := m["method"]; hasMethod {
		name, isText := method.(string)
		switch {
		case !isText || name == "":
			return invalidEntry(line, "its method isn't text")
		case hasResult || hasError:
			return invalidEntry(line, "it has a method, so it is a request or a notification, which has no result or error")
		}
		rec := map[string]any{"type": typeNotification, "method": name}
		if params, has := m["params"]; has {
			switch params.(type) {
			case map[string]any, []any:
				rec["params"] = params
			default:
				return invalidEntry(line, "its params is neither an object nor a list")
			}
		}
		if hasID {
			if _, ok := idKey(rawID); !ok {
				return invalidEntry(line, "a request's id must be a number or a text")
			}
			rec["type"], rec["id"] = typeRequest, rawID
		}
		return rec
	}
	switch {
	case !hasID:
		return invalidEntry(line, "it has neither a method nor an id")
	case hasResult == hasError:
		return invalidEntry(line, "a response has exactly one of result and error")
	case m["params"] != nil:
		return invalidEntry(line, "a response has no params")
	}
	switch _, ok := idKey(rawID); {
	case !ok && rawID != nil:
		return invalidEntry(line, "a response's id must be a number, a text or null")
	case rawID == nil && hasResult:
		return invalidEntry(line, "a response with a null id answers a request the program couldn't read, so it has an error, not a result")
	}
	rec := map[string]any{"type": typeResponse, "id": rawID}
	if hasError {
		e, msg := parseRPCError(errv)
		if msg != "" {
			return invalidEntry(line, "its "+msg)
		}
		rec["error"] = e
	} else {
		rec["result"] = m["result"]
	}
	return rec
}

func idKey(v any) (string, bool) {
	switch x := v.(type) {
	case string:
		return "s:" + x, true
	case json.Number:
		key, ok := number.Key(x)
		return "n:" + key, ok
	}
	return "", false
}

func (s *rpcSession) copies(from, to int) ([]any, bool) {
	out := []any{}
	size := 0
	for i := from; i < to && i < len(s.entries); i++ {
		if len(out) >= fakerec.MaxEntries || size+s.sizes[i] > fakerec.MaxEntryBytes {
			return out, true
		}
		size += s.sizes[i]
		out = append(out, maps.Clone(s.entries[i]))
	}
	return out, false
}

func (d *driver) callRPC(ctx context.Context, proc *process, args any, began time.Time) (protocol.CallResult, error) {
	s := proc.rpc
	if s == nil {
		return protocol.CallResult{}, protocol.Lastingf(protocol.CauseInvalidRequest, "%s: command %s doesn't speak JSON-RPC; give it rpc: lines in the cli driver's policy, or write its stdin with cli.stdin (%s)", opRPC, proc.c.Name, processRule)
	}
	call, probs := parseRPCCall(args)
	if len(probs) > 0 {
		return protocol.CallResult{}, protocol.Lastingf(protocol.CauseInvalidRequest, "%s: %s (%s)", opRPC, problemText(probs), processRule)
	}
	switch {
	case call.replyTo != nil:
		return s.reply(ctx, call, began)
	case call.notify:
		msg := map[string]any{"method": call.method}
		if call.hasParams {
			msg["params"] = call.params
		}
		line, err := s.send(ctx, msg)
		if err != nil {
			return protocol.CallResult{}, s.writeFailed(ctx, "notification "+call.method, err)
		}
		return protocol.CallResult{
			Fact: map[string]any{"command": proc.c.Name, "method": call.method, "exited": proc.exited()},
			Evidence: protocol.Evidence{
				Summary:        fmt.Sprintf("sent notification %s to command %s (pid %d%s)", call.method, proc.c.Name, proc.pid, proc.where),
				RequestExcerpt: excerpt(line, requestExcerptBytes),
				DurationMS:     time.Since(began).Milliseconds(),
			},
		}, nil
	}
	return s.request(ctx, call, began)
}

func (s *rpcSession) writeFailed(ctx context.Context, what string, err error) error {
	p := s.p
	switch {
	case errors.Is(err, errStdinClosed):
		return protocol.Lastingf(protocol.CauseInvalidRequest, "command %s: %s can't be sent: %v (%s)", p.c.Name, what, err, processRule)
	case errors.Is(err, context.DeadlineExceeded), errors.Is(err, context.Canceled):
		return protocol.Errorf(protocol.CauseTimeout, "command %s didn't read %s from its stdin before the step's deadline; the rest is written as it reads", p.c.Name, what)
	}
	return protocol.Errorf(protocol.CauseQueryError, "command %s: writing %s to its stdin failed, as when the program has closed its stdin or exited: %v", p.c.Name, what, err)
}

func (s *rpcSession) request(ctx context.Context, call rpcCall, began time.Time) (protocol.CallResult, error) {
	p := s.p
	s.mu.Lock()
	s.nextID++
	id := s.nextID
	key, _ := idKey(json.Number(strconv.FormatInt(id, 10)))
	got := make(chan int, 1)
	s.pending[key] = got
	from := len(s.entries)
	s.mu.Unlock()
	forget := func() {
		s.mu.Lock()
		delete(s.pending, key)
		s.mu.Unlock()
	}
	msg := map[string]any{"id": id, "method": call.method}
	if call.hasParams {
		msg["params"] = call.params
	}
	what := fmt.Sprintf("request %d (%s)", id, call.method)
	line, err := s.send(ctx, msg)
	if err != nil {
		forget()
		return protocol.CallResult{}, s.writeFailed(ctx, what, err)
	}
	seq := 0
	select {
	case seq = <-got:
	case <-s.gone:
	case <-p.waited:
		t := time.NewTimer(drainGrace)
		select {
		case seq = <-got:
		case <-s.gone:
		case <-t.C:
		}
		t.Stop()
	case <-ctx.Done():
	}
	if seq == 0 {
		select {
		case seq = <-got:
		default:
		}
	}
	forget()
	if seq == 0 && ctx.Err() != nil && !p.hasEnded() {
		return protocol.CallResult{}, protocol.Errorf(protocol.CauseTimeout, "command %s didn't answer %s before the step's deadline; a reply that comes later shows in cli.messages", p.c.Name, what)
	}
	if seq == 0 {
		t := time.NewTimer(drainGrace)
		select {
		case <-p.waited:
		case <-t.C:
		}
		t.Stop()
	}
	fact := map[string]any{"command": p.c.Name, "id": id, "method": call.method, "exited": p.exited()}
	s.mu.Lock()
	to := len(s.entries)
	if seq > 0 {
		to = seq - 1
		reply := s.entries[seq-1]
		for _, k := range []string{"result", "error"} {
			if v, has := reply[k]; has {
				fact[k] = v
			}
		}
	}
	between, cut := s.copies(from, to)
	var why []string
	if cut {
		why = append(why, fmt.Sprintf("%d messages arrived before the reply, and the fact holds the first %d; read them all with cli.messages after %d", to-from, len(between), from))
	}
	overflow := s.overflow
	if seq == 0 && overflow != "" {
		why = append(why, overflow)
	}
	s.mu.Unlock()
	fact["messages"] = between
	fact["overflow"] = len(why) > 0
	if len(why) > 0 {
		fact["overflow_reason"] = strings.Join(why, "; ")
	}
	state := "answered it"
	switch {
	case seq > 0 && fact["error"] != nil:
		state = "answered it with an error"
	case seq == 0 && overflow != "":
		state = "sent no reply the driver read: " + overflow
	case seq == 0:
		state = "ended its output without answering it"
	}
	res := protocol.CallResult{
		Fact: fact,
		Evidence: protocol.Evidence{
			Summary:        fmt.Sprintf("sent %s to command %s (pid %d%s), which %s; %d other messages arrived meanwhile", what, p.c.Name, p.pid, p.where, state, to-from),
			RequestExcerpt: excerpt(line, requestExcerptBytes),
			DurationMS:     time.Since(began).Milliseconds(),
		},
	}
	if seq > 0 {
		res.Evidence.ResponseExcerpt = excerpt(show(fact["result"]), excerptBytes)
		if fact["error"] != nil {
			res.Evidence.ResponseExcerpt = excerpt(show(fact["error"]), excerptBytes)
		}
	}
	return res, nil
}

func (s *rpcSession) reply(ctx context.Context, call rpcCall, began time.Time) (protocol.CallResult, error) {
	p := s.p
	key, ok := idKey(call.replyTo)
	if !ok {
		return protocol.CallResult{}, protocol.Lastingf(protocol.CauseInvalidRequest, "%s: reply_to must be the id of the program's request, a number or a text, not %s (%s)", opRPC, show(call.replyTo), processRule)
	}
	s.mu.Lock()
	at, waits := s.waiting[key]
	if !waits {
		why := s.notWaiting(key, call.replyTo)
		s.mu.Unlock()
		return protocol.CallResult{}, protocol.Errorf(protocol.CauseInvalidRequest, "%s: command %s: %s (%s)", opRPC, p.c.Name, why, processRule)
	}
	delete(s.waiting, key)
	req := s.entries[at]
	method, _ := req["method"].(string)
	s.mu.Unlock()
	msg := map[string]any{"id": req["id"]}
	maps.Copy(msg, call.reply)
	what := fmt.Sprintf("the reply to its request %s (%s)", show(req["id"]), method)
	line, err := s.send(ctx, msg)
	s.mu.Lock()
	if err != nil {
		s.waiting[key] = at
	} else {
		s.entries[at]["answered_by"] = byCLIRPC
	}
	s.mu.Unlock()
	if err != nil {
		return protocol.CallResult{}, s.writeFailed(ctx, what, err)
	}
	return protocol.CallResult{
		Fact: map[string]any{"command": p.c.Name, "reply_to": req["id"], "method": method, "exited": p.exited()},
		Evidence: protocol.Evidence{
			Summary:        fmt.Sprintf("sent command %s (pid %d%s) %s, message %d", p.c.Name, p.pid, p.where, what, at+1),
			RequestExcerpt: excerpt(line, requestExcerptBytes),
			DurationMS:     time.Since(began).Milliseconds(),
		},
	}, nil
}

func (s *rpcSession) notWaiting(key string, replyTo any) string {
	for i, rec := range slices.Backward(s.entries) {
		if k, _ := idKey(rec["id"]); rec["type"] != typeRequest || k != key {
			continue
		}
		by, answered := rec["answered_by"].(string)
		if !answered {
			by = "a cli.rpc reply the driver is still writing"
		}
		return fmt.Sprintf("its request %s (%s, message %d) was already answered, by %s; a request gets one reply", show(rec["id"]), rec["method"], i+1, by)
	}
	var open []string
	for _, i := range slices.Sorted(maps.Values(s.waiting)) {
		open = append(open, fmt.Sprintf("%s (%s)", show(s.entries[i]["id"]), s.entries[i]["method"]))
	}
	id := show(replyTo)
	if len(open) == 0 {
		return fmt.Sprintf("the program has sent no request with id %s, and none of its requests waits for a reply", id)
	}
	return fmt.Sprintf("the program has sent no request with id %s; the ones waiting for a reply are %s; read them with cli.messages, where: { $.type: request }", id, strings.Join(open, ", "))
}

type messagesArgs struct {
	After any            `json:"after"`
	Where map[string]any `json:"where"`
}

func (p *process) callMessages(args any, began time.Time) (protocol.CallResult, error) {
	s := p.rpc
	if s == nil {
		return protocol.CallResult{}, protocol.Lastingf(protocol.CauseInvalidRequest, "%s: command %s doesn't speak JSON-RPC, so it has no messages; give it rpc: lines in the cli driver's policy, or read what it wrote with cli.output (%s)", opMessages, p.c.Name, processRule)
	}
	var a messagesArgs
	if args != nil {
		if err := protocol.Decode(args, &a); err != nil {
			return protocol.CallResult{}, protocol.Lastingf(protocol.CauseInvalidRequest, "%s: with: %v (%s)", opMessages, err, processRule)
		}
	}
	after, err := fakerec.AfterValue(a.After)
	if err != nil {
		return protocol.CallResult{}, protocol.Lastingf(protocol.CauseInvalidRequest, "%s: %v (%s)", opMessages, err, processRule)
	}
	var where fakerec.Where
	if a.Where != nil {
		if where, err = fakerec.ParseWhere(a.Where); err != nil {
			return protocol.CallResult{}, protocol.Lastingf(protocol.CauseInvalidRequest, "%s: %v (%s)", opMessages, err, processRule)
		}
	}
	exited := p.exited()
	s.mu.Lock()
	last := len(s.entries)
	entries := []any{}
	matched, size, full := 0, 0, false
	for i := int(min(after, uint64(last))); i < last; i++ {
		rec := s.entries[i]
		if !where.Holds(rec) {
			continue
		}
		matched++
		if full || len(entries) >= fakerec.MaxEntries || size+s.sizes[i] > fakerec.MaxEntryBytes {
			full = true
			continue
		}
		size += s.sizes[i]
		entries = append(entries, maps.Clone(rec))
	}
	var why []string
	if s.overflow != "" {
		why = append(why, s.overflow)
	}
	if full {
		why = append(why, fmt.Sprintf("%d messages are in scope, and a read answers at most %d (%d MiB) at once; narrow the read with after or where", matched, fakerec.MaxEntries, fakerec.MaxEntryBytes>>20))
	}
	failed := append([]string(nil), s.failed...)
	s.mu.Unlock()
	fact := map[string]any{
		"command":  p.c.Name,
		"count":    matched,
		"entries":  entries,
		"last_seq": last,
		"overflow": len(why) > 0,
		"exited":   exited,
	}
	if len(why) > 0 {
		fact["overflow_reason"] = strings.Join(why, "; ")
	}
	state := "is running"
	if exited {
		p.mu.Lock()
		code, sig := p.exitCode, p.signal
		p.mu.Unlock()
		fact["exit_code"] = code
		state = fmt.Sprintf("exited %d", code)
		if sig != "" {
			fact["signal"] = sig
			state = "was ended by SIG" + sig
		}
	}
	stderr, stderrTotal, stderrDone := p.stderr.snapshot()
	text, cut := keep(stderr, stderrTotal, stderrDone)
	if room := answerBudget - size; jsonSize(text) > room {
		text, cut = fitJSON(text, room), true
	}
	fact["stderr_text"], fact["stderr_truncated"] = text, cut
	scope := "every message"
	if after > 0 || len(where) > 0 {
		scope = fakerec.Scope{After: after, Where: where}.Describe()
	}
	summary := fmt.Sprintf("command %s (pid %d%s) %s; messages (%s) -> %d of %d, last_seq %d", p.c.Name, p.pid, p.where, state, scope, matched, last, last)
	if fact["overflow"] == true {
		summary += " (overflow)"
	}
	if len(failed) > 0 {
		summary += "; " + strings.Join(failed, "; ")
	}
	return protocol.CallResult{Fact: fact, Evidence: protocol.Evidence{Summary: summary, ResponseExcerpt: messagesExcerpt(entries), DurationMS: time.Since(began).Milliseconds()}}, nil
}

func messagesExcerpt(entries []any) string {
	var b strings.Builder
	for _, e := range entries {
		if b.Len() >= excerptBytes {
			break
		}
		b.WriteString(show(e))
		b.WriteByte('\n')
	}
	return excerpt(b.String(), excerptBytes)
}

func excerpt(s string, n int) string {
	if len(s) > n {
		for n > 0 && !utf8.RuneStart(s[n]) {
			n--
		}
		s = s[:n] + "…"
	}
	return strings.ToValidUTF8(s, "�")
}
