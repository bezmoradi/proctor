package stub

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/bezmoradi/proctor/protocol"
	"github.com/bezmoradi/proctor/protocol/refs"
	"github.com/bezmoradi/proctor/protocol/schema"
)

const (
	OpRespond     = "respond"
	MaxAnswers    = 100
	openBraces    = "{{"
	closeBraces   = "}}"
	escapedBraces = `{{"{{"}}`
	templateForms = "{{path.<name>}}, {{query.<name>}}, {{body.<path>}} and {{seq}}"
)

var (
	toolUseSchema = map[string]any{
		"type": "object",
		"properties": map[string]any{
			"name":  map[string]any{"type": "string", "minLength": 1},
			"input": map[string]any{"type": "object"},
		},
		"required":             []string{"name"},
		"additionalProperties": false,
	}
	anthropicSchema = map[string]any{
		"type": "object",
		"properties": map[string]any{
			"text":     map[string]any{"type": "string"},
			"tool_use": toolUseSchema,
			"content": map[string]any{
				"type":     "array",
				"minItems": 1,
				"items": map[string]any{
					"type":                 "object",
					"properties":           map[string]any{"text": map[string]any{"type": "string"}, "tool_use": toolUseSchema},
					"additionalProperties": false,
				},
			},
			"stop_reason":   map[string]any{"type": "string", "enum": []any{"end_turn", "max_tokens", "stop_sequence", "tool_use", "pause_turn", "refusal", "model_context_window_exceeded"}},
			"stop_sequence": map[string]any{"type": "string", "minLength": 1},
			"model":         map[string]any{"type": "string", "minLength": 1},
			"usage": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"input_tokens":  map[string]any{"type": "integer", "minimum": 0},
					"output_tokens": map[string]any{"type": "integer", "minimum": 0},
				},
				"additionalProperties": false,
			},
		},
		"additionalProperties": false,
	}
	openaiSchema = map[string]any{
		"type": "object",
		"properties": map[string]any{
			"text": map[string]any{"type": "string"},
			"tool_calls": map[string]any{
				"type":     "array",
				"minItems": 1,
				"items": map[string]any{
					"type": "object",
					"properties": map[string]any{
						"name":      map[string]any{"type": "string", "minLength": 1},
						"arguments": map[string]any{"type": "object"},
					},
					"required":             []string{"name"},
					"additionalProperties": false,
				},
			},
			"finish_reason": map[string]any{"type": "string", "enum": []any{"stop", "length", "tool_calls", "content_filter"}},
			"model":         map[string]any{"type": "string", "minLength": 1},
			"usage": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"prompt_tokens":     map[string]any{"type": "integer", "minimum": 0},
					"completion_tokens": map[string]any{"type": "integer", "minimum": 0},
				},
				"additionalProperties": false,
			},
		},
		"additionalProperties": false,
	}
	answerSchema = map[string]any{
		"type": "object",
		"properties": map[string]any{
			"status":    map[string]any{"type": "integer", "minimum": 200, "maximum": 599},
			"headers":   map[string]any{"type": "object", "additionalProperties": map[string]any{"type": "string"}},
			"json":      true,
			"text":      map[string]any{"type": "string"},
			"anthropic": anthropicSchema,
			"openai":    openaiSchema,
			"delay":     map[string]any{"type": "string"},
		},
		"additionalProperties": false,
	}
)

var RespondArgsSchema = map[string]any{
	"type": "object",
	"properties": map[string]any{
		"route":   map[string]any{"type": "string"},
		"answers": map[string]any{"type": "array", "minItems": 1, "maxItems": MaxAnswers, "items": answerSchema},
		"for":     map[string]any{"type": "string"},
	},
	"required":             []string{"route", "answers"},
	"additionalProperties": false,
}

var RespondFactSchema = map[string]any{
	"type": "object",
	"properties": map[string]any{
		"id":         map[string]any{"type": "string"},
		"route":      map[string]any{"type": "string"},
		"active":     map[string]any{"type": "boolean"},
		"answers":    map[string]any{"type": "integer", "minimum": 1},
		"expires_at": map[string]any{"type": "string"},
		"last_seq":   map[string]any{"type": "integer", "minimum": 0},
	},
	"required":             []string{"id", "route", "active", "answers", "expires_at", "last_seq"},
	"additionalProperties": false,
}

func validateRespond(p protocol.ValidateParams) protocol.ValidateResult {
	r := protocol.ValidateResult{Kind: protocol.KindAct, Targets: []string{RoutesTarget}}
	pr := problems{&r}
	m, ok := p.Args.(map[string]any)
	if !ok {
		pr.add("EXE-01", "$.with", "with must be an object naming the route and listing its answers")
		return r
	}
	for _, msg := range schema.Check(RespondArgsSchema, m, schema.AllowRefs) {
		pr.add("EXE-01", "$.with", "%s", msg)
	}
	if v, ok := m["route"].(string); ok {
		switch {
		case refs.Has(v):
			pr.add("STUB-01", "$.with.route", "route takes a route id, not a reference, so the step's target is fixed")
		case v == AllRoutes:
			pr.add("STUB-01", "$.with.route", "answers replace one route's answer, so route takes a route id, not %q", AllRoutes)
		case !idRE.MatchString(v):
			pr.add("STUB-01", "$.with.route", "route %q is not a route id (^[a-z][a-z0-9_]{0,62}$)", v)
		default:
			r.Targets = []string{routeTarget(v)}
		}
	}
	if s, ok := m["for"].(string); ok {
		if refs.Has(s) {
			pr.add("STUB-01", "$.with.for", "for can't be a reference; write it out")
		} else if d, err := time.ParseDuration(s); err != nil || d < MinFor || d > MaxFor {
			pr.add("STUB-01", "$.with.for", "for %q must be a duration from 1s to 1h, such as 5m", s)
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
	bodies := 0
	for _, key := range []string{"json", "text", "anthropic", "openai"} {
		if _, ok := a[key]; ok {
			bodies++
		}
	}
	_, ai := a["anthropic"]
	if _, ok := a["openai"]; ok {
		ai = true
	}
	status, hasStatus := a["status"].(json.Number)
	switch {
	case bodies > 1:
		pr.add("STUB-01", at, "an answer takes at most one of json, text, anthropic and openai")
	case bodies == 1 && hasStatus && (status.String() == "204" || status.String() == "304"):
		pr.add("STUB-01", at, "a %s answer has no body; remove json, text, anthropic or openai", status)
	case ai && hasStatus && status.String() != "200":
		pr.add("STUB-01", at+".status", "an anthropic or openai answer is a model's reply, status 200; answer an error with status and json")
	}
	if s, ok := a["status"].(string); ok && refs.Has(s) {
		pr.add("STUB-01", at+".status", "status can't be a reference; write it out")
	}
	if s, ok := a["delay"].(string); ok {
		if refs.Has(s) {
			pr.add("STUB-01", at+".delay", "delay can't be a reference; write it out")
		} else if d, err := time.ParseDuration(s); err != nil || d < MinDelay || d > MaxDelay {
			pr.add("STUB-01", at+".delay", "delay %q must be a duration from 1ms to 10m, such as 200ms", s)
		}
	}
	if h, ok := a["headers"].(map[string]any); ok {
		for _, name := range sortedNames(h) {
			hat := at + ".headers." + name
			switch {
			case !headerNameRE.MatchString(name):
				pr.add("STUB-01", hat, "%q is not a header name", name)
			case forbiddenHeaders[strings.ToLower(name)]:
				pr.add("STUB-01", hat, "an answer can't set %s; the sim sets it", name)
			case ai && strings.EqualFold(name, "content-type"):
				pr.add("STUB-01", hat, "an anthropic or openai answer sets its own Content-Type: JSON or, for a request with stream: true, text/event-stream")
			}
			if s, ok := h[name].(string); ok {
				checkRefs(pr, "HTTP-02", hat, s)
				checkTemplate(pr, hat, s)
				if strings.ContainsAny(s, "\r\n") {
					pr.add("STUB-01", hat, "the value holds a line break; write it on one line")
				}
			}
		}
	}
	for _, key := range []string{"text", "json", "anthropic", "openai"} {
		v, ok := a[key]
		if !ok {
			continue
		}
		walkStrings(v, func(s string) {
			checkRefs(pr, "HTTP-02", at+"."+key, s)
			checkTemplate(pr, at+"."+key, s)
		})
	}
	if v, ok := a["anthropic"].(map[string]any); ok {
		_, content := v["content"]
		_, text := v["text"]
		_, tool := v["tool_use"]
		switch {
		case content && (text || tool):
			pr.add("STUB-01", at+".anthropic", "anthropic takes content, a list of blocks, or text and tool_use, not both")
		case !content && !text && !tool:
			pr.add("STUB-01", at+".anthropic", "anthropic needs text, tool_use or content")
		}
	}
	if v, ok := a["openai"].(map[string]any); ok {
		_, text := v["text"]
		_, calls := v["tool_calls"]
		if !text && !calls {
			pr.add("STUB-01", at+".openai", "openai needs text, tool_calls or both")
		}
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
			pr.add("STUB-01", at, "%q opens {{ that no }} closes; for a literal {{ write %s", s, escapedBraces)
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
			pr.add("STUB-01", at, "unknown template {{%s}}; only %s are supported; for a literal {{ write %s", name, templateForms, escapedBraces)
		}
	}
}

type answerArgs struct {
	Status    *int              `json:"status"`
	Headers   map[string]string `json:"headers"`
	JSON      json.RawMessage   `json:"json"`
	Text      *string           `json:"text"`
	Anthropic json.RawMessage   `json:"anthropic"`
	OpenAI    json.RawMessage   `json:"openai"`
	Delay     *string           `json:"delay"`
}

type respondArgs struct {
	Route   string       `json:"route"`
	Answers []answerArgs `json:"answers"`
	For     *string      `json:"for"`
}

type answerRequest struct {
	Status    int               `json:"status,omitempty"`
	Headers   map[string]string `json:"headers,omitempty"`
	JSON      json.RawMessage   `json:"json,omitempty"`
	Text      *string           `json:"text,omitempty"`
	Anthropic json.RawMessage   `json:"anthropic,omitempty"`
	OpenAI    json.RawMessage   `json:"openai,omitempty"`
	DelayMS   int64             `json:"delay_ms,omitempty"`
}

type answersRequest struct {
	Route   string          `json:"route"`
	Answers []answerRequest `json:"answers"`
	TTLMS   int64           `json:"ttl_ms"`
}

func (d *Driver) respond(ctx context.Context, p protocol.CallParams) (protocol.CallResult, error) {
	start := time.Now()
	var a respondArgs
	if err := protocol.Decode(p.Args, &a); err != nil {
		return protocol.CallResult{}, protocol.Lastingf(protocol.CauseInvalidRequest, "respond: %v", err)
	}
	req := answersRequest{Route: a.Route, TTLMS: DefaultFor.Milliseconds()}
	for i, x := range a.Answers {
		ar := answerRequest{Headers: x.Headers, JSON: x.JSON, Text: x.Text, Anthropic: x.Anthropic, OpenAI: x.OpenAI}
		if x.Status != nil {
			ar.Status = *x.Status
		}
		if x.Delay != nil {
			dl, err := time.ParseDuration(*x.Delay)
			if err != nil || dl < MinDelay || dl > MaxDelay {
				return protocol.CallResult{}, protocol.Lastingf(protocol.CauseInvalidRequest, "STUB-01: answers[%d]: delay %q must be a duration from 1ms to 10m", i, *x.Delay)
			}
			ar.DelayMS = dl.Milliseconds()
		}
		req.Answers = append(req.Answers, ar)
	}
	if a.For != nil {
		dur, err := time.ParseDuration(*a.For)
		if err != nil || dur < MinFor || dur > MaxFor {
			return protocol.CallResult{}, protocol.Lastingf(protocol.CauseInvalidRequest, "STUB-01: for %q must be a duration from 1s to 1h", *a.For)
		}
		req.TTLMS = dur.Milliseconds()
	}
	payload, err := json.Marshal(req)
	if err != nil {
		return protocol.CallResult{}, protocol.Lastingf(protocol.CauseInvalidRequest, "respond: %v", err)
	}
	status, body, err := d.do(ctx, http.MethodPost, FaultsPath, payload)
	if err != nil {
		return protocol.CallResult{}, err
	}
	se := readSimError(body)
	switch {
	case status == http.StatusConflict && se.Fault != nil:
		return protocol.CallResult{}, protocol.Lastingf(protocol.CauseInvalidRequest, "STUB-03: answers on route %s would overlap the active fault or answers %s on route %s, which expire at %s; ones an earlier scenario or run left behind block new ones until they expire or are deleted with DELETE %s/%s", a.Route, se.Fault.ID, se.Fault.Route, se.Fault.ExpiresAt, FaultsPath, se.Fault.ID)
	case status == http.StatusNotFound && se.Code == "unknown_route":
		return protocol.CallResult{}, protocol.Lastingf(protocol.CauseInvalidRequest, "STUB-02: %s; name a route the sim's route file has, or add it there", se.Error)
	case status == http.StatusNotFound:
		return protocol.CallResult{}, protocol.Lastingf(protocol.CauseUnreadableResponse, "POST %s answered 404; the endpoint must be %s", FaultsPath, SimName)
	case status == http.StatusBadRequest:
		return protocol.CallResult{}, protocol.Lastingf(protocol.CauseInvalidRequest, "STUB-01: the sim refused the answers: %s", se.Error)
	case status != http.StatusCreated:
		return protocol.CallResult{}, protocol.Errorf(protocol.CauseUnreadableResponse, "POST %s answered %d: %s", FaultsPath, status, se.Error)
	}
	var out struct {
		ID        string  `json:"id"`
		Route     string  `json:"route"`
		ExpiresAt string  `json:"expires_at"`
		LastSeq   *uint64 `json:"last_seq"`
	}
	if err := json.Unmarshal(body, &out); err != nil || out.ID == "" || out.LastSeq == nil {
		return protocol.CallResult{}, protocol.Errorf(protocol.CauseUnreadableResponse, "POST %s: the answer is not a fault from %s", FaultsPath, SimName)
	}
	d.open[out.ID] = out.Route
	return protocol.CallResult{
		Fact:   map[string]any{"id": out.ID, "route": out.Route, "active": true, "answers": len(req.Answers), "expires_at": out.ExpiresAt, "last_seq": *out.LastSeq},
		Handle: out.ID,
		Evidence: protocol.Evidence{
			Summary:        fmt.Sprintf("respond (route %s: %d answers, for %s) -> answers %s until %s, after request %d", out.Route, len(req.Answers), time.Duration(req.TTLMS)*time.Millisecond, out.ID, out.ExpiresAt, *out.LastSeq),
			RequestExcerpt: "POST " + FaultsPath + "\n" + string(payload),
			DurationMS:     time.Since(start).Milliseconds(),
		},
	}, nil
}
