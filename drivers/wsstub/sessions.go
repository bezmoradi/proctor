package wsstub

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

var SessionsArgsSchema = map[string]any{
	"type": "object",
	"properties": map[string]any{
		"route": map[string]any{"type": "string"},
		"after": map[string]any{"type": []string{"integer", "string"}, "minimum": 0},
	},
	"additionalProperties": false,
}

var messageSchema = map[string]any{
	"type": "object",
	"properties": map[string]any{
		"type":      map[string]any{"type": "string", "enum": []string{"text", "binary"}},
		"bytes":     map[string]any{"type": "integer", "minimum": 0},
		"text":      map[string]any{"type": "string"},
		"json":      true,
		"truncated": map[string]any{"type": "boolean"},
	},
	"required":             []string{"type", "bytes"},
	"additionalProperties": false,
}

var sessionSchema = map[string]any{
	"type": "object",
	"properties": map[string]any{
		"seq":                map[string]any{"type": "integer", "minimum": 1},
		"at":                 map[string]any{"type": "string"},
		"route":              map[string]any{"type": "string"},
		"path":               map[string]any{"type": "string"},
		"tls":                map[string]any{"type": "boolean"},
		"query":              stringLists,
		"headers":            stringLists,
		"status":             map[string]any{"type": "integer", "minimum": 0},
		"upgraded":           map[string]any{"type": "boolean"},
		"subprotocol":        map[string]any{"type": "string"},
		"script":             map[string]any{"type": "string"},
		"open":               map[string]any{"type": "boolean"},
		"messages":           map[string]any{"type": "array", "items": messageSchema},
		"messages_truncated": map[string]any{"type": "boolean"},
		"text_frames":        map[string]any{"type": "integer", "minimum": 0},
		"binary_frames":      map[string]any{"type": "integer", "minimum": 0},
		"binary_bytes":       map[string]any{"type": "integer", "minimum": 0},
		"min_binary_bytes":   map[string]any{"type": "integer", "minimum": 0},
		"max_binary_bytes":   map[string]any{"type": "integer", "minimum": 0},
		"matched":            map[string]any{"type": "array", "items": map[string]any{"type": "integer", "minimum": 0}},
		"closed_by":          map[string]any{"type": "string", "enum": []string{"", "client", "server", "dropped"}},
		"close_code":         map[string]any{"type": "integer", "minimum": 0},
		"close_reason":       map[string]any{"type": "string"},
	},
	"required":             []string{"seq", "at", "route", "path", "tls", "query", "headers", "status", "upgraded", "subprotocol", "script", "open", "messages", "messages_truncated", "text_frames", "binary_frames", "binary_bytes", "min_binary_bytes", "max_binary_bytes", "matched", "closed_by", "close_code", "close_reason"},
	"additionalProperties": false,
}

var SessionsFactSchema = map[string]any{
	"type": "object",
	"properties": map[string]any{
		"count":           map[string]any{"type": "integer", "minimum": 0},
		"sessions":        map[string]any{"type": "array", "items": sessionSchema},
		"unmatched":       map[string]any{"type": "integer", "minimum": 0},
		"last_seq":        map[string]any{"type": "integer", "minimum": 0},
		"overflow":        map[string]any{"type": "boolean"},
		"overflow_reason": map[string]any{"type": "string"},
	},
	"required":             []string{"count", "sessions", "unmatched", "last_seq", "overflow"},
	"additionalProperties": false,
}

type problems struct {
	r *protocol.ValidateResult
}

func (pr problems) add(rule, path, format string, args ...any) {
	pr.r.Problems = append(pr.r.Problems, protocol.Problem{Rule: rule, Message: fmt.Sprintf(format, args...), Path: path})
}

func routeTarget(route string) string {
	if route == "" {
		return RoutesTarget
	}
	return RoutesTarget + "/" + route
}

func argsOrEmpty(v any) any {
	if v == nil {
		return map[string]any{}
	}
	return v
}

func validateSessions(p protocol.ValidateParams) protocol.ValidateResult {
	yes := true
	r := protocol.ValidateResult{Kind: protocol.KindObserve, StateCheck: &yes, Targets: []string{RoutesTarget}}
	pr := problems{&r}
	if p.Setup {
		pr.add("FIX-03", "$.do", "reading the sim's session log is a verification step; setup goes through the application, so move this read into a scenario's steps")
	}
	if p.Args != nil {
		if _, ok := p.Args.(map[string]any); !ok {
			pr.add("EXE-01", "$.with", "with must be an object with optional route and after")
			return r
		}
	}
	for _, msg := range schema.Check(SessionsArgsSchema, argsOrEmpty(p.Args), schema.AllowRefs) {
		pr.add("EXE-01", "$.with", "%s", msg)
	}
	m, _ := p.Args.(map[string]any)
	if v, ok := m["route"].(string); ok {
		switch {
		case refs.Has(v):
			pr.add("EXE-01", "$.with.route", "route takes a route id from the route file, not a reference, so the step's target is fixed")
		case !idRE.MatchString(v):
			pr.add("EXE-01", "$.with.route", "route %q is not a route id (^[a-z][a-z0-9_]{0,62}$); leave route out to read every session", v)
		default:
			r.Targets = []string{routeTarget(v)}
		}
	}
	if v, ok := m["after"].(string); ok {
		checkRefs(pr, "$.with.after", v)
		if name, whole := refs.Whole(v); !whole || name == "run.id" {
			pr.add("EXE-01", "$.with.after", "after takes a whole number or a saved mark written as the whole value, such as \"${mark}\" saved from $.last_seq")
		}
	}
	r.Refs = refs.NamesIn(p.Args)
	return r
}

type sessionsAnswer struct {
	LastSeq      *uint64           `json:"last_seq"`
	FirstKeptSeq uint64            `json:"first_kept_seq"`
	More         bool              `json:"more"`
	Total        int               `json:"total"`
	Unmatched    int               `json:"unmatched"`
	Recorded     int               `json:"recorded"`
	Sessions     []json.RawMessage `json:"sessions"`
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

func (d *Driver) sessions(ctx context.Context, p protocol.CallParams) (protocol.CallResult, error) {
	start := time.Now()
	var a struct {
		Route *string `json:"route"`
		After any     `json:"after"`
	}
	if p.Args != nil {
		if err := protocol.Decode(p.Args, &a); err != nil {
			return protocol.CallResult{}, protocol.Lastingf(protocol.CauseInvalidRequest, "sessions: %v", err)
		}
	}
	after, err := afterValue(a.After)
	if err != nil {
		return protocol.CallResult{}, protocol.Lastingf(protocol.CauseInvalidRequest, "sessions: %v", err)
	}
	q := url.Values{}
	var scope []string
	if a.Route != nil {
		q.Set("route", *a.Route)
		scope = append(scope, "route "+*a.Route)
	}
	if a.After != nil {
		q.Set("after", strconv.FormatUint(after, 10))
		scope = append(scope, fmt.Sprintf("after %d", after))
	}
	target := SessionsPath
	if len(q) > 0 {
		target += "?" + q.Encode()
	}
	status, body, err := d.do(ctx, http.MethodGet, target, nil)
	if err != nil {
		return protocol.CallResult{}, err
	}
	se := readSimError(body)
	switch {
	case status == http.StatusBadRequest && se.Code == "unknown_route":
		return protocol.CallResult{}, protocol.Lastingf(protocol.CauseInvalidRequest, "WSSTUB-02: %s; name a route the sim's route file has, or add it there", se.Error)
	case status == http.StatusNotFound:
		return protocol.CallResult{}, protocol.Lastingf(protocol.CauseUnreadableResponse, "GET %s answered 404; the endpoint must be %s", SessionsPath, SimName)
	case status != http.StatusOK:
		return protocol.CallResult{}, protocol.Errorf(protocol.CauseUnreadableResponse, "GET %s answered %d: %s", SessionsPath, status, se.Error)
	}
	var ans sessionsAnswer
	if err := json.Unmarshal(body, &ans); err != nil || ans.LastSeq == nil || ans.Sessions == nil {
		return protocol.CallResult{}, protocol.Errorf(protocol.CauseUnreadableResponse, "GET %s: the answer is not %s's session log", SessionsPath, SimName)
	}
	sessions := make([]any, 0, len(ans.Sessions))
	var cut, cutText []string
	open := 0
	for _, raw := range ans.Sessions {
		v, err := decodeNumber(raw)
		if err != nil {
			return protocol.CallResult{}, protocol.Errorf(protocol.CauseUnreadableResponse, "GET %s: a session in the answer can't be read: %v", SessionsPath, err)
		}
		if m, ok := v.(map[string]any); ok {
			if m["messages_truncated"] == true {
				cut = append(cut, fmt.Sprint(m["seq"]))
			}
			if msgs, ok := m["messages"].([]any); ok {
				for _, e := range msgs {
					if mm, ok := e.(map[string]any); ok && mm["truncated"] == true {
						cutText = append(cutText, fmt.Sprint(m["seq"]))
						break
					}
				}
			}
			if m["open"] == true {
				open++
			}
		}
		sessions = append(sessions, v)
	}
	var reasons []string
	if ans.FirstKeptSeq > 0 && after < ans.FirstKeptSeq-1 {
		reasons = append(reasons, fmt.Sprintf("sessions %d to %d were dropped from the sim's log, which keeps the newest 1,000 sessions and 64 MiB", after+1, ans.FirstKeptSeq-1))
	}
	if ans.More {
		reasons = append(reasons, fmt.Sprintf("%d sessions are in scope, and the sim answers at most 100 (12 MiB) at once", ans.Total))
	}
	if len(cut) > 0 {
		reasons = append(reasons, fmt.Sprintf("session %s has more messages than the sim keeps (1,000 or 1 MiB of text a session; messages_truncated)", strings.Join(cut, ", ")))
	}
	if len(cutText) > 0 {
		reasons = append(reasons, fmt.Sprintf("a text message of session %s was cut at 64 KiB (truncated)", strings.Join(cutText, ", ")))
	}
	fact := map[string]any{
		"count":     len(sessions),
		"sessions":  sessions,
		"unmatched": ans.Unmatched,
		"last_seq":  *ans.LastSeq,
		"overflow":  len(reasons) > 0,
	}
	if len(reasons) > 0 {
		fact["overflow_reason"] = strings.Join(reasons, "; ") + "; narrow the read with after or route"
	}
	what := "every session"
	if len(scope) > 0 {
		what = strings.Join(scope, ", ")
	}
	noun := "sessions"
	if len(sessions) == 1 {
		noun = "session"
	}
	summary := fmt.Sprintf("sessions (%s) -> %d %s of %d recorded", what, len(sessions), noun, ans.Recorded)
	if open > 0 {
		summary += fmt.Sprintf(", %d still open", open)
	}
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
