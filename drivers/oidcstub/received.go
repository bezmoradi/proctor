package oidcstub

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

var Endpoints = []string{"discovery", "jwks", "authorize", "token", "userinfo", "introspect", "revoke", "end_session"}

var stringLists = map[string]any{"type": "object", "additionalProperties": map[string]any{"type": "array", "items": map[string]any{"type": "string"}}}

var ReceivedArgsSchema = map[string]any{
	"type": "object",
	"properties": map[string]any{
		"endpoint": map[string]any{"type": "string"},
		"client":   map[string]any{"type": "string"},
		"after":    map[string]any{"type": []string{"integer", "string"}, "minimum": 0},
	},
	"additionalProperties": false,
}

var requestSchema = map[string]any{
	"type": "object",
	"properties": map[string]any{
		"seq":            map[string]any{"type": "integer", "minimum": 1},
		"at":             map[string]any{"type": "string"},
		"endpoint":       map[string]any{"type": "string"},
		"method":         map[string]any{"type": "string"},
		"host":           map[string]any{"type": "string"},
		"path":           map[string]any{"type": "string"},
		"tls":            map[string]any{"type": "boolean"},
		"query":          stringLists,
		"headers":        stringLists,
		"form":           stringLists,
		"body_text":      map[string]any{"type": "string"},
		"body_bytes":     map[string]any{"type": "integer", "minimum": 0},
		"body_truncated": map[string]any{"type": "boolean"},
		"client":         map[string]any{"type": "string"},
		"user":           map[string]any{"type": "string"},
		"status":         map[string]any{"type": "integer", "minimum": 0},
		"error":          map[string]any{"type": "string"},
		"login":          map[string]any{"type": "string"},
	},
	"required":             []string{"seq", "at", "endpoint", "method", "host", "path", "tls", "query", "headers", "form", "body_bytes", "body_truncated", "client", "user", "status", "error", "login"},
	"additionalProperties": false,
}

var ReceivedFactSchema = map[string]any{
	"type": "object",
	"properties": map[string]any{
		"count":           map[string]any{"type": "integer", "minimum": 0},
		"requests":        map[string]any{"type": "array", "items": requestSchema},
		"unmatched":       map[string]any{"type": "integer", "minimum": 0},
		"last_seq":        map[string]any{"type": "integer", "minimum": 0},
		"overflow":        map[string]any{"type": "boolean"},
		"overflow_reason": map[string]any{"type": "string"},
	},
	"required":             []string{"count", "requests", "unmatched", "last_seq", "overflow"},
	"additionalProperties": false,
}

type problems struct {
	r *protocol.ValidateResult
}

func (pr problems) add(rule, path, format string, args ...any) {
	pr.r.Problems = append(pr.r.Problems, protocol.Problem{Rule: rule, Message: fmt.Sprintf(format, args...), Path: path})
}

func clientTarget(client string) string {
	if client == "" {
		return ClientsTarget
	}
	return ClientsTarget + "/" + client
}

func argsOrEmpty(v any) any {
	if v == nil {
		return map[string]any{}
	}
	return v
}

func contains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

func checkClientID(pr problems, rule, path string, v string) bool {
	switch {
	case refs.Has(v):
		pr.add(rule, path, "client takes a client id from the sim's configuration, not a reference, so the step's target is fixed")
	case !clientIDRE.MatchString(v):
		pr.add(rule, path, "client %q is not a client id (^[A-Za-z0-9][A-Za-z0-9._~-]{0,127}$)", v)
	default:
		return true
	}
	return false
}

func validateReceived(p protocol.ValidateParams) protocol.ValidateResult {
	yes := true
	r := protocol.ValidateResult{Kind: protocol.KindObserve, StateCheck: &yes, Targets: []string{ClientsTarget}}
	pr := problems{&r}
	if p.Setup {
		pr.add("FIX-03", "$.do", "reading the sim's request log is a verification step; setup goes through the application, so move this read into a scenario's steps")
	}
	if p.Args != nil {
		if _, ok := p.Args.(map[string]any); !ok {
			pr.add("EXE-01", "$.with", "with must be an object with optional endpoint, client and after")
			return r
		}
	}
	for _, msg := range schema.Check(ReceivedArgsSchema, argsOrEmpty(p.Args), schema.AllowRefs) {
		pr.add("EXE-01", "$.with", "%s", msg)
	}
	m, _ := p.Args.(map[string]any)
	if v, ok := m["endpoint"].(string); ok && !contains(Endpoints, v) {
		pr.add("EXE-01", "$.with.endpoint", "endpoint %q is not one of the sim's endpoints: %s", v, strings.Join(Endpoints, ", "))
	}
	if v, ok := m["client"].(string); ok && checkClientID(pr, "EXE-01", "$.with.client", v) {
		r.Targets = []string{clientTarget(v)}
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

type receivedAnswer struct {
	LastSeq      *uint64           `json:"last_seq"`
	FirstKeptSeq uint64            `json:"first_kept_seq"`
	More         bool              `json:"more"`
	Total        int               `json:"total"`
	Unmatched    int               `json:"unmatched"`
	Recorded     int               `json:"recorded"`
	Requests     []json.RawMessage `json:"requests"`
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
	var a struct {
		Endpoint *string `json:"endpoint"`
		Client   *string `json:"client"`
		After    any     `json:"after"`
	}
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
	if a.Endpoint != nil {
		q.Set("endpoint", *a.Endpoint)
		scope = append(scope, "endpoint "+*a.Endpoint)
	}
	if a.Client != nil {
		q.Set("client", *a.Client)
		scope = append(scope, "client "+*a.Client)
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
	case status == http.StatusBadRequest && (se.Code == "unknown_client" || se.Code == "unknown_route"):
		return protocol.CallResult{}, protocol.Lastingf(protocol.CauseInvalidRequest, "OIDCSTUB-02: %s; name a client or user the sim's configuration has, or add it there", se.Error)
	case status == http.StatusNotFound:
		return protocol.CallResult{}, protocol.Lastingf(protocol.CauseUnreadableResponse, "GET %s answered 404; the endpoint must be %s", ReceivedPath, SimName)
	case status != http.StatusOK:
		return protocol.CallResult{}, protocol.Errorf(protocol.CauseUnreadableResponse, "GET %s answered %d: %s", ReceivedPath, status, se.Error)
	}
	var ans receivedAnswer
	if err := json.Unmarshal(body, &ans); err != nil || ans.LastSeq == nil || ans.Requests == nil {
		return protocol.CallResult{}, protocol.Errorf(protocol.CauseUnreadableResponse, "GET %s: the answer is not %s's request log", ReceivedPath, SimName)
	}
	requests := make([]any, 0, len(ans.Requests))
	var cut []string
	for _, raw := range ans.Requests {
		v, err := decodeNumber(raw)
		if err != nil {
			return protocol.CallResult{}, protocol.Errorf(protocol.CauseUnreadableResponse, "GET %s: a request in the answer can't be read: %v", ReceivedPath, err)
		}
		if m, ok := v.(map[string]any); ok && m["body_truncated"] == true {
			cut = append(cut, fmt.Sprint(m["seq"]))
		}
		requests = append(requests, v)
	}
	var reasons []string
	if ans.FirstKeptSeq > 0 && after < ans.FirstKeptSeq-1 {
		reasons = append(reasons, fmt.Sprintf("requests %d to %d were dropped from the sim's log, which keeps the newest 10,000 requests and 64 MiB", after+1, ans.FirstKeptSeq-1))
	}
	if ans.More {
		reasons = append(reasons, fmt.Sprintf("%d requests are in scope, and the sim answers at most 100 (12 MiB) at once", ans.Total))
	}
	if len(cut) > 0 {
		reasons = append(reasons, fmt.Sprintf("the body of request %s was cut at 64 KiB or wasn't read past 1 MiB (body_truncated)", strings.Join(cut, ", ")))
	}
	fact := map[string]any{
		"count":     len(requests),
		"requests":  requests,
		"unmatched": ans.Unmatched,
		"last_seq":  *ans.LastSeq,
		"overflow":  len(reasons) > 0,
	}
	if len(reasons) > 0 {
		fact["overflow_reason"] = strings.Join(reasons, "; ") + "; narrow the read with after, endpoint or client"
	}
	what := "every request"
	if len(scope) > 0 {
		what = strings.Join(scope, ", ")
	}
	noun := "requests"
	if len(requests) == 1 {
		noun = "request"
	}
	summary := fmt.Sprintf("received (%s) -> %d %s of %d recorded", what, len(requests), noun, ans.Recorded)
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
