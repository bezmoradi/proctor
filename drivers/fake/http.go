package fake

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/bezmoradi/proctor/protocol"
	"github.com/bezmoradi/proctor/protocol/duration"
	"github.com/bezmoradi/proctor/protocol/plural"
	"github.com/bezmoradi/proctor/protocol/refs"
)

const (
	MinDelay        = time.Millisecond
	MaxDelay        = 10 * time.Minute
	MinFor          = time.Second
	MaxFor          = time.Hour
	DefaultFor      = 10 * time.Minute
	MaxTimes        = 10000
	MaxAnswers      = 100
	MaxStreamEvents = 1000000
	MaxStreamSplit  = 64
	AllRoutes       = "*"
	usageOmit       = "omit"
	ThenRoute       = "route"
	ThenKeep        = "keep"
	openBraces      = "{{"
	closeBraces     = "}}"
	escapedBraces   = `{{"{{"}}`
	templateForms   = "{{path.<name>}}, {{query.<name>}}, {{body.<path>}} and {{seq}}"
	aiResponses     = "openai_responses"
)

var (
	headerNameRE  = regexp.MustCompile("^[!#$%&'*+\\-.^_`|~0-9A-Za-z]+$")
	toolIDRE      = regexp.MustCompile(`^[A-Za-z0-9_-]*$`)
	modeledBlocks = []string{"text", "tool_use", "thinking", "redacted_thinking", "compaction"}
	aiAnswers     = []string{"anthropic", "openai", aiResponses}
	answerBodies  = append(append([]string{"json", "text"}, aiAnswers...), "error")
	apiErrors     = []any{"anthropic.enforced_spend_limit_reached", "anthropic.extended_thinking_not_supported", "anthropic.not_found", "anthropic.prefill_not_supported"}
)

var forbiddenHeaders = map[string]bool{"content-length": true, "transfer-encoding": true, "connection": true}

var httpFailSchema = argsOf(map[string]any{
	"route":   str,
	"status":  map[string]any{"type": "integer", "minimum": 100, "maximum": 599},
	"headers": map[string]any{"type": "object", "additionalProperties": str},
	"json":    true,
	"text":    str,
	"reset":   boolSchema,
	"delay":   str,
	"times":   map[string]any{"type": "integer", "minimum": 1, "maximum": MaxTimes},
	"for":     str,
}, "route")

var (
	toolIDSchema  = map[string]any{"type": "string", "minLength": 1}
	toolUseSchema = obj(map[string]any{"id": toolIDSchema, "name": map[string]any{"type": "string", "minLength": 1}, "input": map[string]any{"type": []any{"object", "string"}}}, "name")
	opaqueText    = map[string]any{"type": "string", "minLength": 1}
	rawSchema     = map[string]any{"type": "object", "properties": map[string]any{"type": map[string]any{"type": "string", "minLength": 1}}, "required": []string{"type"}}
	blockSchema   = obj(map[string]any{
		"text":              str,
		"tool_use":          toolUseSchema,
		"thinking":          obj(map[string]any{"text": str, "signature": opaqueText}, "text"),
		"redacted_thinking": opaqueText,
		"compaction":        obj(map[string]any{"content": map[string]any{"type": []any{"string", "null"}}, "encrypted_content": opaqueText, "signature": opaqueText}, "content"),
		"block":             rawSchema,
	})
	aiStreamSchema = obj(map[string]any{
		"pause":      str,
		"stop_after": map[string]any{"type": "integer", "minimum": 0, "maximum": MaxStreamEvents},
		"split":      map[string]any{"type": "integer", "minimum": 1, "maximum": MaxStreamSplit},
		"stall":      str,
		"error":      obj(map[string]any{"type": map[string]any{"type": "string", "minLength": 1}, "message": map[string]any{"type": "string", "minLength": 1}}, "type", "message"),
		"drop":       map[string]any{"type": "boolean", "enum": []any{true}},
	})
	anthropicSchema = obj(map[string]any{
		"text":     str,
		"tool_use": toolUseSchema,
		"content": map[string]any{
			"type":     "array",
			"minItems": 1,
			"items":    blockSchema,
		},
		"stop_reason":   map[string]any{"type": "string", "enum": []any{"end_turn", "max_tokens", "stop_sequence", "tool_use", "pause_turn", "refusal", "model_context_window_exceeded", "compaction"}},
		"stop_sequence": map[string]any{"type": "string", "minLength": 1},
		"model":         map[string]any{"type": "string", "minLength": 1},
		"usage": usageSchema(map[string]any{"input_tokens": count, "output_tokens": count, "cache_creation_input_tokens": count, "cache_read_input_tokens": count, "iterations": map[string]any{
			"type":     "array",
			"minItems": 1,
			"items":    obj(map[string]any{"type": map[string]any{"type": "string", "enum": []any{"compaction", "message"}}, "input_tokens": count, "output_tokens": count}, "type"),
		}}),
		"stream": aiStreamSchema,
	})
	openaiSchema = obj(map[string]any{
		"text": str,
		"tool_calls": map[string]any{
			"type":     "array",
			"minItems": 1,
			"items":    obj(map[string]any{"id": toolIDSchema, "name": map[string]any{"type": "string", "minLength": 1}, "arguments": map[string]any{"type": []any{"object", "string"}}}, "name"),
		},
		"finish_reason": map[string]any{"type": "string", "enum": []any{"stop", "length", "tool_calls", "content_filter"}},
		"model":         map[string]any{"type": "string", "minLength": 1},
		"usage":         usageSchema(map[string]any{"prompt_tokens": count, "completion_tokens": count, "prompt_tokens_details": obj(map[string]any{"cached_tokens": count}, "cached_tokens")}),
		"stream":        aiStreamSchema,
	})
	responsesSchema = obj(map[string]any{
		"text": str,
		"function_calls": map[string]any{
			"type":     "array",
			"minItems": 1,
			"items":    obj(map[string]any{"call_id": toolIDSchema, "name": map[string]any{"type": "string", "minLength": 1}, "arguments": map[string]any{"type": []any{"object", "string"}}}, "name"),
		},
		"model": map[string]any{"type": "string", "minLength": 1},
		"usage": usageSchema(map[string]any{
			"input_tokens":          count,
			"output_tokens":         count,
			"input_tokens_details":  obj(map[string]any{"cached_tokens": count, "cache_write_tokens": count}),
			"output_tokens_details": obj(map[string]any{"reasoning_tokens": count}),
		}),
		"stream": aiStreamSchema,
	})
	answerSchema = obj(map[string]any{
		"status":    map[string]any{"type": "integer", "minimum": 200, "maximum": 599},
		"headers":   map[string]any{"type": "object", "additionalProperties": str},
		"json":      true,
		"text":      str,
		"anthropic": anthropicSchema,
		"openai":    openaiSchema,
		aiResponses: responsesSchema,
		"error":     map[string]any{"type": "string", "enum": apiErrors},
		"delay":     str,
	})
)

func usageSchema(props map[string]any) map[string]any {
	s := obj(props)
	s["type"] = []any{"object", "string"}
	return s
}

var RespondArgsSchema = argsOf(map[string]any{
	"route":   str,
	"answers": map[string]any{"type": "array", "minItems": 1, "maxItems": MaxAnswers, "items": answerSchema},
	"then":    map[string]any{"type": "string", "enum": []string{ThenRoute, ThenKeep}},
	"for":     str,
}, "route", "answers")

var (
	failArgsSchema   = unionOf(httpFailSchema, grpcFailSchema, mailFailSchema)
	scriptArgsSchema = unionOf(ScriptArgsSchema, MCPScriptArgsSchema)
)

func routeTarget(route string) string {
	if route == AllRoutes || route == "" {
		return routesTarget
	}
	return routesTarget + "/" + route
}

func walkStrings(v any, f func(string)) {
	switch x := v.(type) {
	case string:
		f(x)
	case map[string]any:
		for k, e := range x {
			f(k)
			walkStrings(e, f)
		}
	case []any:
		for _, e := range x {
			walkStrings(e, f)
		}
	}
}

func checkHeaders(pr problems, at string, h map[string]any, what string, template bool) {
	for _, name := range slices.Sorted(maps.Keys(h)) {
		hat := at + "." + name
		switch {
		case !headerNameRE.MatchString(name):
			pr.add(RuleArgs, hat, "%q is not a header name", name)
		case forbiddenHeaders[strings.ToLower(name)]:
			pr.add(RuleArgs, hat, "%s can't set %s; the sim sets it", what, name)
		}
		if s, ok := h[name].(string); ok {
			checkRefs(pr, hat, s)
			if template {
				checkTemplate(pr, hat, s)
			}
			if strings.ContainsAny(s, "\r\n") {
				pr.add(RuleArgs, hat, "the value holds a line break; write it on one line")
			}
		}
	}
}

func validateHTTPFail(p protocol.ValidateParams) protocol.ValidateResult {
	r := protocol.ValidateResult{Kind: protocol.KindAct, Targets: []string{routesTarget}}
	pr := problems{&r}
	m, ok := modeArgs(pr, p, httpFailSchema, ModeHTTP, OpFail, "naming the route and the fault: status, reset: true or delay")
	if !ok {
		return r
	}
	if v, ok := m["route"].(string); ok {
		switch {
		case refs.Has(v):
			pr.add(RuleArgs, "$.with.route", "route takes a route id or %q, not a reference, so the step's target is fixed", AllRoutes)
		case v != AllRoutes && !idRE.MatchString(v):
			pr.add(RuleArgs, "$.with.route", "route %q is neither a route id (^[a-z][a-z0-9_]{0,62}$) nor %q for every request", v, AllRoutes)
		default:
			r.Targets = []string{routeTarget(v)}
		}
	}
	for _, key := range []string{"status", "reset", "delay", "times", "for"} {
		if s, ok := m[key].(string); ok && refs.Has(s) {
			pr.add(RuleArgs, "$.with."+key, "%s can't be a reference; write it out", key)
		}
	}
	_, hasStatus := m["status"]
	_, hasReset := m["reset"]
	_, hasDelay := m["delay"]
	_, hasHeaders := m["headers"]
	_, hasJSON := m["json"]
	_, hasText := m["text"]
	if n, ok := m["status"].(json.Number); ok {
		if i, err := n.Int64(); err == nil && (i < 400 || i > 599) {
			pr.add(RuleArgs, "$.with.status", "fail injects only faults, and status %d isn't a 4xx or 5xx error; give the route another answer with respond, whose then: keep repeats its last answer until the scenario ends", i)
		}
	}
	switch {
	case hasReset && m["reset"] != true:
		pr.add(RuleArgs, "$.with.reset", "reset takes only true; leave it out for a fault that answers")
	case hasReset && (hasStatus || hasHeaders || hasJSON || hasText):
		pr.add(RuleArgs, "$.with", "reset: true closes the connection without an answer, so it can't come with status, headers, json or text")
	case !hasStatus && (hasHeaders || hasJSON || hasText):
		pr.add(RuleArgs, "$.with", "headers, json and text describe the fault's answer, so they need a status")
	case !hasStatus && !hasReset && !hasDelay:
		pr.add(RuleArgs, "$.with", "give the fault: status (with optional headers and json or text), reset: true, or delay, alone or before either")
	}
	if hasJSON && hasText {
		pr.add(RuleArgs, "$.with", "give json or text, not both")
	}
	if s, ok := m["delay"].(string); ok && !refs.Has(s) {
		if d, err := duration.Parse(s); err != nil || d < MinDelay || d > MaxDelay {
			pr.add(RuleArgs, "$.with.delay", "delay %q must be a duration from 1ms to 10m, such as 5s", s)
		}
	}
	if s, ok := m["for"].(string); ok && !refs.Has(s) {
		if d, err := duration.Parse(s); err != nil || d < MinFor || d > MaxFor {
			pr.add(RuleArgs, "$.with.for", "for %q must be a duration from 1s to 1h, such as 5m", s)
		}
	}
	if h, ok := m["headers"].(map[string]any); ok {
		checkHeaders(pr, "$.with.headers", h, "a fault", false)
	}
	if s, ok := m["text"].(string); ok {
		checkRefs(pr, "$.with.text", s)
	}
	if v, ok := m["json"]; ok {
		walkStrings(v, func(s string) { checkRefs(pr, "$.with.json", s) })
	}
	r.Refs = refs.NamesIn(p.Args)
	return r
}

func validateRespond(p protocol.ValidateParams) protocol.ValidateResult {
	r := protocol.ValidateResult{Kind: protocol.KindAct, Targets: []string{routesTarget}}
	pr := problems{&r}
	m, ok := modeArgs(pr, p, RespondArgsSchema, ModeHTTP, OpRespond, "naming the route and listing its answers")
	if !ok {
		return r
	}
	if v, ok := m["route"].(string); ok {
		switch {
		case refs.Has(v):
			pr.add(RuleArgs, "$.with.route", "route takes a route id, not a reference, so the step's target is fixed")
		case v == AllRoutes:
			pr.add(RuleArgs, "$.with.route", "answers replace one route's answer, so route takes a route id, not %q", AllRoutes)
		case !idRE.MatchString(v):
			pr.add(RuleArgs, "$.with.route", "route %q is not a route id (^[a-z][a-z0-9_]{0,62}$)", v)
		default:
			r.Targets = []string{routeTarget(v)}
		}
	}
	if s, ok := m["then"].(string); ok && refs.Has(s) {
		pr.add(RuleArgs, "$.with.then", "then can't be a reference; write keep or route")
	}
	if s, ok := m["for"].(string); ok {
		if refs.Has(s) {
			pr.add(RuleArgs, "$.with.for", "for can't be a reference; write it out")
		} else if d, err := duration.Parse(s); err != nil || d < MinFor || d > MaxFor {
			pr.add(RuleArgs, "$.with.for", "for %q must be a duration from 1s to 1h, such as 5m", s)
		}
	}
	list, _ := m["answers"].([]any)
	for i, e := range list {
		if a, ok := e.(map[string]any); ok {
			validateAnswer(pr, fmt.Sprintf("$.with.answers[%d]", i), a)
		}
	}
	r.Refs = refs.NamesIn(p.Args)
	return r
}

func validateAnswer(pr problems, at string, a map[string]any) {
	bodies, ai := 0, false
	for _, key := range answerBodies {
		if _, ok := a[key]; ok {
			bodies++
			ai = ai || slices.Contains(aiAnswers, key)
		}
	}
	status, hasStatus := a["status"].(json.Number)
	switch {
	case bodies > 1:
		pr.add(RuleArgs, at, "an answer takes at most one of %s", listText(answerBodies, "and"))
	case bodies == 1 && hasStatus && (status.String() == "204" || status.String() == "304"):
		pr.add(RuleArgs, at, "a %s answer has no body; remove %s", status, listText(answerBodies, "or"))
	case ai && hasStatus && status.String() != "200":
		pr.add(RuleArgs, at+".status", "an %s answer is a model's reply, status 200; answer an error with status and json", listText(aiAnswers, "or"))
	case a["error"] != nil && a["status"] != nil:
		pr.add(RuleArgs, at+".status", "an error answer takes its status from the catalog; remove status")
	}
	if s, ok := a["status"].(string); ok && refs.Has(s) {
		pr.add(RuleArgs, at+".status", "status can't be a reference; write it out")
	}
	if s, ok := a["delay"].(string); ok {
		if refs.Has(s) {
			pr.add(RuleArgs, at+".delay", "delay can't be a reference; write it out")
		} else if d, err := duration.Parse(s); err != nil || d < MinDelay || d > MaxDelay {
			pr.add(RuleArgs, at+".delay", "delay %q must be a duration from 1ms to 10m, such as 200ms", s)
		}
	}
	if h, ok := a["headers"].(map[string]any); ok {
		checkHeaders(pr, at+".headers", h, "an answer", true)
		if ai || a["error"] != nil {
			for name := range h {
				if strings.EqualFold(name, "content-type") {
					pr.add(RuleArgs, at+".headers."+name, "an %s answer sets its own Content-Type: JSON or, for a request with stream: true, text/event-stream; an error answer's is JSON", listText(aiAnswers, "or"))
				}
			}
		}
	}
	for _, key := range answerBodies {
		v, ok := a[key]
		if !ok {
			continue
		}
		walkStrings(v, func(s string) {
			checkRefs(pr, at+"."+key, s)
			checkTemplate(pr, at+"."+key, s)
		})
	}
	if v, ok := a["anthropic"].(map[string]any); ok {
		_, content := v["content"]
		_, text := v["text"]
		_, tool := v["tool_use"]
		switch {
		case content && (text || tool):
			pr.add(RuleArgs, at+".anthropic", "anthropic takes content, a list of blocks, or text and tool_use, not both")
		case !content && !text && !tool:
			pr.add(RuleArgs, at+".anthropic", "anthropic needs text, tool_use or content")
		}
	}
	if v, ok := a["openai"].(map[string]any); ok {
		_, text := v["text"]
		_, calls := v["tool_calls"]
		if !text && !calls {
			pr.add(RuleArgs, at+".openai", "openai needs text, tool_calls or both")
		}
	}
	if v, ok := a[aiResponses].(map[string]any); ok {
		_, text := v["text"]
		_, calls := v["function_calls"]
		if !text && !calls {
			pr.add(RuleArgs, at+"."+aiResponses, "openai_responses needs text, function_calls or both")
		}
	}
	for _, kind := range aiAnswers {
		v, ok := a[kind].(map[string]any)
		if !ok {
			continue
		}
		if st, ok := v["stream"].(map[string]any); ok {
			validateStream(pr, at+"."+kind+".stream", st)
		}
		if u, isText := v["usage"].(string); isText && u != usageOmit {
			pr.add(RuleArgs, at+"."+kind+".usage", "usage is %s, for an answer without usage, or a mapping of token counts", usageOmit)
		}
		checkToolIDs(pr, at+"."+kind, v)
		checkRawBlocks(pr, at+"."+kind, v)
	}
}

func checkToolIDs(pr problems, at string, ai map[string]any) {
	seen := map[string]bool{}
	checkKey := func(where, key string, call map[string]any) {
		id, isText := call[key].(string)
		if !isText {
			return
		}
		if seen[id] {
			pr.add(RuleArgs, where+"."+key, "%s %q is another call's id in this answer; give each call its own", key, id)
		}
		seen[id] = true
		if refs.Has(id) {
			return
		}
		for _, part := range literalParts(id) {
			if !toolIDRE.MatchString(part) {
				pr.add(RuleArgs, where+"."+key, "%s %q may hold only letters, digits, _ and -, and templates", key, id)
				return
			}
		}
	}
	check := func(where string, call map[string]any) { checkKey(where, "id", call) }
	if tu, ok := ai["tool_use"].(map[string]any); ok {
		check(at+".tool_use", tu)
	}
	list, _ := ai["content"].([]any)
	for i, e := range list {
		b, _ := e.(map[string]any)
		if tu, ok := b["tool_use"].(map[string]any); ok {
			check(fmt.Sprintf("%s.content[%d].tool_use", at, i), tu)
		}
	}
	calls, _ := ai["tool_calls"].([]any)
	for i, e := range calls {
		if c, ok := e.(map[string]any); ok {
			check(fmt.Sprintf("%s.tool_calls[%d]", at, i), c)
		}
	}
	functions, _ := ai["function_calls"].([]any)
	for i, e := range functions {
		if c, ok := e.(map[string]any); ok {
			checkKey(fmt.Sprintf("%s.function_calls[%d]", at, i), "call_id", c)
		}
	}
}

func listText(items []string, conj string) string {
	return strings.Join(items[:len(items)-1], ", ") + " " + conj + " " + items[len(items)-1]
}

func checkRawBlocks(pr problems, at string, ai map[string]any) {
	list, _ := ai["content"].([]any)
	for i, e := range list {
		b, _ := e.(map[string]any)
		raw, ok := b["block"].(map[string]any)
		if !ok {
			continue
		}
		if t, isText := raw["type"].(string); isText && slices.Contains(modeledBlocks, t) {
			pr.add(RuleArgs, fmt.Sprintf("%s.content[%d].block.type", at, i), "type %s is a block the sim builds itself; write it as { %s: ... }", t, t)
		}
	}
}

func literalParts(s string) []string {
	var out []string
	for {
		j := strings.Index(s, openBraces)
		if j < 0 {
			return append(out, s)
		}
		out = append(out, s[:j])
		end := strings.Index(s[j:], closeBraces)
		if end < 0 {
			return out
		}
		s = s[j+end+len(closeBraces):]
	}
}

func validateStream(pr problems, at string, st map[string]any) {
	if len(st) == 0 {
		pr.add(RuleArgs, at, "stream needs one or more of pause, stop_after, split, stall, error and drop")
	}
	for _, k := range []string{"pause", "stall"} {
		s, ok := st[k].(string)
		if !ok {
			continue
		}
		if refs.Has(s) {
			pr.add(RuleArgs, at+"."+k, "%s can't be a reference; write it out", k)
		} else if d, err := duration.Parse(s); err != nil || d < MinDelay || d > MaxDelay {
			pr.add(RuleArgs, at+"."+k, "%s %q must be a duration from 1ms to 10m, such as 200ms", k, s)
		}
	}
	for _, k := range []string{"stop_after", "split"} {
		if s, ok := st[k].(string); ok && refs.Has(s) {
			pr.add(RuleArgs, at+"."+k, "%s can't be a reference; write it out", k)
		}
	}
	_, hasError := st["error"]
	_, hasDrop := st["drop"]
	_, hasStop := st["stop_after"]
	switch {
	case hasError && hasDrop:
		pr.add(RuleArgs, at, "stream takes error or drop, not both")
	case (hasError || hasDrop) && !hasStop:
		pr.add(RuleArgs, at, "error and drop need stop_after, the number of events sent before them")
	}
	if _, hasStall := st["stall"]; hasStall && !hasStop {
		pr.add(RuleArgs, at, "stall needs stop_after, the number of events sent before the stream stalls")
	}
}

func checkTemplate(pr problems, at, s string) {
	for {
		j := strings.Index(s, openBraces)
		if j < 0 {
			return
		}
		for j+2 < len(s) && s[j+2] == '{' {
			j++
		}
		s = s[j:]
		if strings.HasPrefix(s, escapedBraces) {
			s = s[len(escapedBraces):]
			continue
		}
		end := strings.Index(s[2:], closeBraces)
		if end < 0 {
			pr.add(RuleArgs, at, "%q opens {{ that no }} closes; for a literal {{ write %s", s, escapedBraces)
			return
		}
		name := s[2 : 2+end]
		s = s[2+end+2:]
		ok := name == "seq"
		for _, prefix := range []string{"path.", "query.", "body."} {
			if rest, found := strings.CutPrefix(name, prefix); found && rest != "" && !strings.ContainsAny(rest, " \t{}") && !strings.Contains(rest, "..") && !strings.HasSuffix(rest, ".") && !strings.HasPrefix(rest, ".") {
				ok = true
			}
		}
		if !ok {
			pr.add(RuleArgs, at, "unknown template {{%s}}; only %s are supported; for a literal {{ write %s", name, templateForms, escapedBraces)
		}
	}
}

func parseFor(v any) (time.Duration, error) {
	if v == nil {
		return DefaultFor, nil
	}
	s, _ := v.(string)
	d, err := duration.Parse(s)
	if err != nil || d < MinFor || d > MaxFor {
		return 0, protocol.Lastingf(protocol.CauseInvalidRequest, "%s: for %q must be a duration from 1s to 1h", RuleArgs, s)
	}
	return d, nil
}

func parseDelay(v *string) (int64, error) {
	if v == nil {
		return 0, nil
	}
	dl, err := duration.Parse(*v)
	if err != nil || dl < MinDelay || dl > MaxDelay {
		return 0, protocol.Lastingf(protocol.CauseInvalidRequest, "%s: delay %q must be a duration from 1ms to 10m", RuleArgs, *v)
	}
	return dl.Milliseconds(), nil
}

func (d *Driver) httpFail(ctx context.Context, p protocol.CallParams) (protocol.CallResult, error) {
	var a struct {
		Route   string            `json:"route"`
		Status  *int              `json:"status"`
		Headers map[string]string `json:"headers"`
		JSON    json.RawMessage   `json:"json"`
		Text    *string           `json:"text"`
		Reset   *bool             `json:"reset"`
		Delay   *string           `json:"delay"`
		Times   *int              `json:"times"`
		For     any               `json:"for"`
	}
	if err := protocol.Decode(p.Args, &a); err != nil {
		return protocol.CallResult{}, protocol.Lastingf(protocol.CauseInvalidRequest, "fail: %v (%s)", err, RuleArgs)
	}
	if a.Status != nil && (*a.Status < 400 || *a.Status > 599) {
		return protocol.CallResult{}, protocol.Lastingf(protocol.CauseInvalidRequest, "%s: fail injects only faults, and status %d isn't a 4xx or 5xx error; give another answer with respond", RuleArgs, *a.Status)
	}
	ttl, err := parseFor(a.For)
	if err != nil {
		return protocol.CallResult{}, err
	}
	delay, err := parseDelay(a.Delay)
	if err != nil {
		return protocol.CallResult{}, err
	}
	req := map[string]any{"route": a.Route, "ttl_ms": ttl.Milliseconds()}
	var parts []string
	if delay > 0 {
		req["delay_ms"] = delay
		parts = append(parts, "delay "+duration.Format(time.Duration(delay)*time.Millisecond))
	}
	if a.Status != nil {
		req["status"] = *a.Status
		parts = append(parts, "status "+strconv.Itoa(*a.Status))
	}
	if a.Headers != nil {
		req["headers"] = a.Headers
	}
	if a.JSON != nil {
		req["json"] = a.JSON
	}
	if a.Text != nil {
		req["text"] = *a.Text
	}
	if a.Reset != nil && *a.Reset {
		req["reset"] = true
		parts = append(parts, "reset")
	}
	if a.Times != nil {
		req["times"] = *a.Times
		parts = append(parts, fmt.Sprintf("%d times", *a.Times))
	}
	parts = append(parts, "for "+duration.Format(ttl))
	return d.post(ctx, control{
		unasked: a.For == nil,
		op:      OpFail, path: FaultsPath, noun: "fault",
		target:  func(out map[string]any) string { return routesTarget + "/" + textOf(out, "route") },
		unknown: []string{"unknown_route"}, advice: "name a route the sim's route file has, or add it there",
		summary: func(c controlResult) string {
			return fmt.Sprintf("fail (route %s: %s) -> fault %s until %s, after request %d", c.target, strings.Join(parts, ", "), c.id, c.expiresAt, c.lastSeq)
		},
	}, req, "route "+a.Route)
}

func (d *Driver) respond(ctx context.Context, p protocol.CallParams) (protocol.CallResult, error) {
	var a struct {
		Route   string `json:"route"`
		Answers []struct {
			Status    *int              `json:"status"`
			Headers   map[string]string `json:"headers"`
			JSON      json.RawMessage   `json:"json"`
			Text      *string           `json:"text"`
			Anthropic json.RawMessage   `json:"anthropic"`
			OpenAI    json.RawMessage   `json:"openai"`
			Responses json.RawMessage   `json:"openai_responses"`
			Error     *string           `json:"error"`
			Delay     *string           `json:"delay"`
		} `json:"answers"`
		Then string `json:"then"`
		For  any    `json:"for"`
	}
	if err := protocol.Decode(p.Args, &a); err != nil {
		return protocol.CallResult{}, protocol.Lastingf(protocol.CauseInvalidRequest, "respond: %v (%s)", err, RuleArgs)
	}
	ttl, err := parseFor(a.For)
	if err != nil {
		return protocol.CallResult{}, err
	}
	then := a.Then
	if then == "" {
		then = ThenRoute
	}
	if then != ThenRoute && then != ThenKeep {
		return protocol.CallResult{}, protocol.Lastingf(protocol.CauseInvalidRequest, "%s: then %q must be keep or route", RuleArgs, then)
	}
	answers := make([]map[string]any, 0, len(a.Answers))
	for i, x := range a.Answers {
		ar := map[string]any{}
		if x.Status != nil {
			ar["status"] = *x.Status
		}
		if x.Headers != nil {
			ar["headers"] = x.Headers
		}
		for k, v := range map[string]json.RawMessage{"json": x.JSON, "anthropic": x.Anthropic, "openai": x.OpenAI, aiResponses: x.Responses} {
			if v != nil {
				ar[k] = v
			}
		}
		if x.Text != nil {
			ar["text"] = *x.Text
		}
		if x.Error != nil {
			ar["error"] = *x.Error
		}
		delay, err := parseDelay(x.Delay)
		if err != nil {
			return protocol.CallResult{}, protocol.Lastingf(protocol.CauseInvalidRequest, "answers[%d]: %v", i, err)
		}
		if delay > 0 {
			ar["delay_ms"] = delay
		}
		answers = append(answers, ar)
	}
	req := map[string]any{"route": a.Route, "answers": answers, "then": then, "ttl_ms": ttl.Milliseconds()}
	return d.post(ctx, control{
		unasked: a.For == nil,
		op:      OpRespond, path: FaultsPath, noun: "answers",
		target:  func(out map[string]any) string { return routesTarget + "/" + textOf(out, "route") },
		unknown: []string{"unknown_route"}, advice: "name a route the sim's route file has, or add it there",
		summary: func(c controlResult) string {
			after := "then the route's own answer"
			if then == ThenKeep {
				after = "then the last of them again"
			}
			return fmt.Sprintf("respond (route %s: %s, %s, for %s) -> answers %s until %s, after request %d", c.target, plural.Count(len(answers), "answer"), after, duration.Format(ttl), c.id, c.expiresAt, c.lastSeq)
		},
	}, req, "route "+a.Route)
}
