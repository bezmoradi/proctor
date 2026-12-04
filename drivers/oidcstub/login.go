package oidcstub

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/bezmoradi/proctor/protocol"
	"github.com/bezmoradi/proctor/protocol/refs"
	"github.com/bezmoradi/proctor/protocol/schema"
)

const (
	MinFor     = time.Second
	MaxFor     = time.Hour
	DefaultFor = 10 * time.Minute
	MaxTimes   = 10000
	rule01     = "OIDCSTUB-01"
)

var (
	varName  = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*(\.[A-Za-z_][A-Za-z0-9_]*)?$`)
	secretRE = regexp.MustCompile(`^secret\.`)
)

var AuthorizeErrors = []string{"access_denied", "account_selection_required", "consent_required", "interaction_required", "invalid_request", "invalid_scope", "login_required", "server_error", "temporarily_unavailable", "unauthorized_client", "unsupported_response_type"}

var TokenErrors = []string{"invalid_client", "invalid_grant", "invalid_request", "invalid_scope", "server_error", "temporarily_unavailable", "unauthorized_client", "unsupported_grant_type"}

type lifetime struct {
	name     string
	min, max time.Duration
}

var lifetimes = []lifetime{
	{"code", time.Second, 10 * time.Minute},
	{"access_token", time.Second, 24 * time.Hour},
	{"id_token", time.Second, 24 * time.Hour},
	{"refresh_token", time.Second, 720 * time.Hour},
}

func obj(props map[string]any, required ...string) map[string]any {
	s := map[string]any{"type": "object", "properties": props, "additionalProperties": false}
	if len(required) > 0 {
		s["required"] = required
	}
	return s
}

var (
	str          = map[string]any{"type": "string"}
	claimsSchema = map[string]any{"type": "object"}
)

var LoginArgsSchema = obj(map[string]any{
	"client":              str,
	"user":                str,
	"error":               obj(map[string]any{"code": str, "description": str}, "code"),
	"token_error":         obj(map[string]any{"code": str, "description": str, "status": map[string]any{"type": "integer", "minimum": 400, "maximum": 599}}, "code"),
	"claims":              claimsSchema,
	"access_token_claims": claimsSchema,
	"lifetimes":           obj(map[string]any{"code": str, "access_token": str, "id_token": str, "refresh_token": str}),
	"times":               map[string]any{"type": "integer", "minimum": 1, "maximum": MaxTimes},
	"for":                 str,
}, "client")

var LoginFactSchema = obj(map[string]any{
	"id":         str,
	"client":     str,
	"active":     map[string]any{"type": "boolean"},
	"expires_at": str,
	"last_seq":   map[string]any{"type": "integer", "minimum": 0},
}, "id", "client", "active", "expires_at", "last_seq")

func references(s string) ([]string, error) {
	var names []string
	found, err := refs.Names(s)
	if err != nil {
		return nil, err
	}
	for _, m := range found {
		if m != "run.id" && !varName.MatchString(m) && !refs.IsFill(m) && !secretRE.MatchString(m) && !refs.Computed(m) {
			return nil, fmt.Errorf("unsupported reference ${%s}: supported are ${run.id}, ${<identity>.<value>} and ${name} for values saved by earlier steps", m)
		}
		names = append(names, m)
	}
	return names, nil
}

func checkRefs(pr problems, path, s string) {
	names, err := references(s)
	if err != nil {
		pr.add(rule01, path, "%v", err)
		return
	}
	for _, n := range names {
		if refs.IsFill(n) || secretRE.MatchString(n) {
			pr.add(rule01, path, "${%s} can't be used with the oidcstub driver: the tokens the sim issues, its request log and the report would hold it", n)
		}
	}
}

func literal(pr problems, path string, v any) bool {
	if s, ok := v.(string); ok && refs.Has(s) {
		pr.add(rule01, path, "%s can't be a reference; write it out", path)
		return false
	}
	return true
}

func walkData(pr problems, path string, v any) {
	switch x := v.(type) {
	case string:
		checkRefs(pr, path, x)
	case map[string]any:
		for _, k := range sortedKeys(x) {
			checkRefs(pr, path, k)
			walkData(pr, path+"."+k, x[k])
		}
	case []any:
		for i, e := range x {
			walkData(pr, fmt.Sprintf("%s[%d]", path, i), e)
		}
	}
}

func sortedKeys(m map[string]any) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func checkDuration(pr problems, path string, v any, min, max time.Duration, example string) {
	s, ok := v.(string)
	if !ok || !literal(pr, path, v) {
		return
	}
	if d, err := time.ParseDuration(s); err != nil || d < min || d > max {
		pr.add(rule01, path, "%s %q must be a duration from %s to %s, such as %s", path[strings.LastIndex(path, ".")+1:], s, short(min), short(max), example)
	}
}

func short(d time.Duration) string {
	switch {
	case d >= time.Hour && d%time.Hour == 0:
		return fmt.Sprintf("%dh", d/time.Hour)
	case d >= time.Minute && d%time.Minute == 0:
		return fmt.Sprintf("%dm", d/time.Minute)
	case d >= time.Second && d%time.Second == 0:
		return fmt.Sprintf("%ds", d/time.Second)
	}
	return d.String()
}

func checkCode(pr problems, path string, v any, allowed []string) {
	if s, ok := v.(string); ok && literal(pr, path, s) && !contains(allowed, s) {
		pr.add(rule01, path, "%q is not one of %s", s, strings.Join(allowed, ", "))
	}
}

func validateLogin(p protocol.ValidateParams) protocol.ValidateResult {
	r := protocol.ValidateResult{Kind: protocol.KindAct, Targets: []string{ClientsTarget}}
	pr := problems{&r}
	m, ok := p.Args.(map[string]any)
	if !ok {
		pr.add("EXE-01", "$.with", "with must be an object naming the client and who logs in through it: user, or error")
		return r
	}
	for _, msg := range schema.Check(LoginArgsSchema, m, schema.AllowRefs) {
		pr.add("EXE-01", "$.with", "%s", msg)
	}
	if v, ok := m["client"].(string); ok && checkClientID(pr, rule01, "$.with.client", v) {
		r.Targets = []string{clientTarget(v)}
	}
	if v, ok := m["user"].(string); ok && literal(pr, "$.with.user", v) && !userIDRE.MatchString(v) {
		pr.add(rule01, "$.with.user", "user %q is not a user id from the sim's configuration (^[a-z][a-z0-9_]{0,62}$)", v)
	}
	if e, ok := m["error"].(map[string]any); ok {
		var others []string
		for _, k := range []string{"user", "token_error", "claims", "access_token_claims", "lifetimes"} {
			if _, has := m[k]; has {
				others = append(others, k)
			}
		}
		if len(others) > 0 {
			pr.add(rule01, "$.with", "a login that answers an error logs nobody in, so error can't come with %s", strings.Join(others, ", "))
		}
		checkCode(pr, "$.with.error.code", e["code"], AuthorizeErrors)
		if s, ok := e["description"].(string); ok {
			checkRefs(pr, "$.with.error.description", s)
		}
	}
	if e, ok := m["token_error"].(map[string]any); ok {
		checkCode(pr, "$.with.token_error.code", e["code"], TokenErrors)
		literal(pr, "$.with.token_error.status", e["status"])
		if s, ok := e["description"].(string); ok {
			checkRefs(pr, "$.with.token_error.description", s)
		}
	}
	for _, k := range []string{"claims", "access_token_claims"} {
		if c, ok := m[k].(map[string]any); ok {
			walkData(pr, "$.with."+k, c)
		}
	}
	if c, ok := m["claims"].(map[string]any); ok {
		if v, has := c["sub"]; has {
			if _, isText := v.(string); !isText {
				pr.add(rule01, "$.with.claims.sub", "sub must be text")
			}
		}
	}
	if l, ok := m["lifetimes"].(map[string]any); ok {
		for _, lt := range lifetimes {
			if v, has := l[lt.name]; has {
				checkDuration(pr, "$.with.lifetimes."+lt.name, v, lt.min, lt.max, "2s")
			}
		}
	}
	literal(pr, "$.with.times", m["times"])
	if v, has := m["for"]; has {
		checkDuration(pr, "$.with.for", v, MinFor, MaxFor, "5m")
	}
	r.Refs = refs.NamesIn(p.Args)
	return r
}

func (d *Driver) login(ctx context.Context, p protocol.CallParams) (protocol.CallResult, error) {
	start := time.Now()
	args, ok := p.Args.(map[string]any)
	if !ok {
		return protocol.CallResult{}, protocol.Lastingf(protocol.CauseInvalidRequest, "%s: with must be an object", rule01)
	}
	client, _ := args["client"].(string)
	req := map[string]any{"ttl_ms": DefaultFor.Milliseconds()}
	ttl := DefaultFor
	for k, v := range args {
		switch k {
		case "for":
			s, _ := v.(string)
			dur, err := time.ParseDuration(s)
			if err != nil || dur < MinFor || dur > MaxFor {
				return protocol.CallResult{}, protocol.Lastingf(protocol.CauseInvalidRequest, "%s: for %q must be a duration from 1s to 1h", rule01, s)
			}
			ttl = dur
			req["ttl_ms"] = dur.Milliseconds()
		case "lifetimes":
			l, _ := v.(map[string]any)
			ms := map[string]any{}
			for name, raw := range l {
				s, _ := raw.(string)
				dur, err := time.ParseDuration(s)
				if err != nil {
					return protocol.CallResult{}, protocol.Lastingf(protocol.CauseInvalidRequest, "%s: lifetimes.%s %q is not a duration", rule01, name, s)
				}
				ms[name] = dur.Milliseconds()
			}
			req["lifetimes_ms"] = ms
		default:
			req[k] = v
		}
	}
	payload, err := json.Marshal(req)
	if err != nil {
		return protocol.CallResult{}, protocol.Lastingf(protocol.CauseInvalidRequest, "login: %v", err)
	}
	status, body, err := d.do(ctx, http.MethodPost, LoginsPath, payload)
	if err != nil {
		return protocol.CallResult{}, err
	}
	se := readSimError(body)
	switch {
	case status == http.StatusConflict && se.Login != nil:
		return protocol.CallResult{}, protocol.Lastingf(protocol.CauseInvalidRequest, "OIDCSTUB-03: client %s already has the active login %s, which expires at %s; a login an earlier scenario or run left behind blocks a new one until it expires or is deleted with DELETE %s/%s", client, se.Login.ID, se.Login.ExpiresAt, LoginsPath, se.Login.ID)
	case status == http.StatusNotFound && (se.Code == "unknown_client" || se.Code == "unknown_user"):
		return protocol.CallResult{}, protocol.Lastingf(protocol.CauseInvalidRequest, "OIDCSTUB-02: %s; name a client or user the sim's configuration has, or add it there", se.Error)
	case status == http.StatusNotFound:
		return protocol.CallResult{}, protocol.Lastingf(protocol.CauseUnreadableResponse, "POST %s answered 404; the endpoint must be %s", LoginsPath, SimName)
	case status == http.StatusBadRequest:
		return protocol.CallResult{}, protocol.Lastingf(protocol.CauseInvalidRequest, "%s: the sim refused the login: %s", rule01, se.Error)
	case status != http.StatusCreated:
		return protocol.CallResult{}, protocol.Errorf(protocol.CauseUnreadableResponse, "POST %s answered %d: %s", LoginsPath, status, se.Error)
	}
	var out struct {
		ID        string  `json:"id"`
		Client    string  `json:"client"`
		ExpiresAt string  `json:"expires_at"`
		LastSeq   *uint64 `json:"last_seq"`
	}
	if err := json.Unmarshal(body, &out); err != nil || out.ID == "" || out.LastSeq == nil {
		return protocol.CallResult{}, protocol.Errorf(protocol.CauseUnreadableResponse, "POST %s: the answer is not a login from %s", LoginsPath, SimName)
	}
	d.open[out.ID] = out.Client
	how := "logs in the first user"
	if u, ok := args["user"].(string); ok {
		how = "logs in " + u
	}
	if e, ok := args["error"].(map[string]any); ok {
		how = fmt.Sprintf("answers %v", e["code"])
	}
	return protocol.CallResult{
		Fact:   map[string]any{"id": out.ID, "client": out.Client, "active": true, "expires_at": out.ExpiresAt, "last_seq": *out.LastSeq},
		Handle: out.ID,
		Evidence: protocol.Evidence{
			Summary:        fmt.Sprintf("login (client %s, for %s) -> login %s %s until %s, after request %d", out.Client, short(ttl), out.ID, how, out.ExpiresAt, *out.LastSeq),
			RequestExcerpt: "POST " + LoginsPath + "\n" + string(payload),
			DurationMS:     time.Since(start).Milliseconds(),
		},
	}, nil
}
