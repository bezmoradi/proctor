package fake

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/bezmoradi/proctor/protocol"
	"github.com/bezmoradi/proctor/protocol/duration"
	"github.com/bezmoradi/proctor/protocol/refs"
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

var claimsSchema = map[string]any{"type": "object"}

var LoginArgsSchema = argsOf(map[string]any{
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

func checkCode(pr problems, path string, v any, allowed []string) {
	if s, ok := v.(string); ok && literal(pr, path, s) && !slices.Contains(allowed, s) {
		pr.add(RuleArgs, path, "%q is not one of %s", s, strings.Join(allowed, ", "))
	}
}

func validateLogin(p protocol.ValidateParams) protocol.ValidateResult {
	r := protocol.ValidateResult{Kind: protocol.KindAct, Targets: []string{clientsTarget}}
	pr := problems{&r}
	m, ok := modeArgs(pr, p, LoginArgsSchema, ModeOIDC, OpLogin, "naming the client and who logs in through it: user, or error")
	if !ok {
		return r
	}
	if v, ok := m["client"].(string); ok {
		switch {
		case refs.Has(v):
			pr.add(RuleArgs, "$.with.client", "client takes a client id from the sim's configuration, not a reference, so the step's target is fixed")
		case !clientIDRE.MatchString(v):
			pr.add(RuleArgs, "$.with.client", "client %q is not a client id (^[A-Za-z0-9][A-Za-z0-9._~-]{0,127}$)", v)
		default:
			r.Targets = []string{clientsTarget + "/" + v}
		}
	}
	if v, ok := m["user"].(string); ok && literal(pr, "$.with.user", v) && !userIDRE.MatchString(v) {
		pr.add(RuleArgs, "$.with.user", "user %q is not a user id from the sim's configuration (^[a-z][a-z0-9_]{0,62}$)", v)
	}
	if e, ok := m["error"].(map[string]any); ok {
		var others []string
		for _, k := range []string{"user", "token_error", "claims", "access_token_claims", "lifetimes"} {
			if _, has := m[k]; has {
				others = append(others, k)
			}
		}
		if len(others) > 0 {
			pr.add(RuleArgs, "$.with", "a login that answers an error logs nobody in, so error can't come with %s", strings.Join(others, ", "))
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
				pr.add(RuleArgs, "$.with.claims.sub", "sub must be text")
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
	args, ok := p.Args.(map[string]any)
	if !ok {
		return protocol.CallResult{}, protocol.Lastingf(protocol.CauseInvalidRequest, "%s: with must be an object", RuleArgs)
	}
	client, _ := args["client"].(string)
	ttl, err := parseFor(args["for"])
	if err != nil {
		return protocol.CallResult{}, err
	}
	req := map[string]any{"ttl_ms": ttl.Milliseconds()}
	for k, v := range args {
		switch k {
		case "for":
		case "lifetimes":
			l, _ := v.(map[string]any)
			ms := map[string]any{}
			for name, raw := range l {
				s, _ := raw.(string)
				dur, err := duration.Parse(s)
				if err != nil {
					return protocol.CallResult{}, protocol.Lastingf(protocol.CauseInvalidRequest, "%s: lifetimes.%s: %v", RuleArgs, name, err)
				}
				ms[name] = dur.Milliseconds()
			}
			req["lifetimes_ms"] = ms
		default:
			req[k] = v
		}
	}
	how := "logs in the first user"
	if u, ok := args["user"].(string); ok {
		how = "logs in " + u
	}
	if e, ok := args["error"].(map[string]any); ok {
		how = fmt.Sprintf("answers %v", e["code"])
	}
	return d.post(ctx, control{
		unasked: args["for"] == nil,
		op:      OpLogin, path: LoginsPath, noun: "login",
		target:  func(out map[string]any) string { return clientsTarget + "/" + textOf(out, "client") },
		unknown: []string{"unknown_client", "unknown_user"}, advice: "name a client or user the sim's configuration has, or add it there",
		summary: func(c controlResult) string {
			return fmt.Sprintf("login (client %s, for %s) -> login %s %s until %s, after request %d", c.target, duration.Format(ttl), c.id, how, c.expiresAt, c.lastSeq)
		},
	}, req, "client "+client)
}
