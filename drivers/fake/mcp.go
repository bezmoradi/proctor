package fake

import (
	"context"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/bezmoradi/proctor/protocol"
	"github.com/bezmoradi/proctor/protocol/duration"
	"github.com/bezmoradi/proctor/protocol/refs"
)

const (
	serversTarget = "servers"
	mcpMaxFill    = 256 << 20
	mcpNotify     = "notifications/"
)

var (
	mcpMethodRE   = regexp.MustCompile(`^[A-Za-z0-9_./-]{1,128}$`)
	mcpCopyRE     = regexp.MustCompile(`^\{\{(message|reply)((?:\.[^.{}]+)*)\}\}$`)
	mcpFillRE     = regexp.MustCompile(`^\{\{fill ([1-9][0-9]{0,9})\}\}$`)
	mcpActionKeys = []string{"result", "error", "notify", "request", "tools", "delay", "hang", "raw", "stderr", "close"}
)

var (
	mcpCallSchema   = obj(map[string]any{"method": str, "params": map[string]any{"type": "object"}}, "method")
	mcpActionSchema = obj(map[string]any{
		"result":  true,
		"error":   obj(map[string]any{"code": intSchema, "message": str, "data": true}, "code", "message"),
		"notify":  mcpCallSchema,
		"request": mcpCallSchema,
		"tools":   str,
		"delay":   str,
		"hang":    boolSchema,
		"raw":     str,
		"stderr":  str,
		"close":   boolSchema,
	})
	mcpActions    = map[string]any{"type": "array", "items": mcpActionSchema, "maxItems": 100}
	mcpRuleSchema = obj(map[string]any{
		"match": obj(map[string]any{"method": str, "params": map[string]any{"type": "object"}}, "method"),
		"sse":   boolSchema,
		"then":  mcpActions,
	}, "match", "then")
)

var MCPScriptArgsSchema = argsOf(map[string]any{
	"server":         str,
	"for":            str,
	"tool_sets":      map[string]any{"type": "object", "additionalProperties": map[string]any{"type": "array", "items": map[string]any{"type": "object"}, "maxItems": 200}},
	"on_initialized": mcpActions,
	"on_message":     map[string]any{"type": "array", "items": mcpRuleSchema, "maxItems": 100},
	"push":           mcpActions,
}, "server")

type mcpList struct {
	message bool
	answers bool
}

func checkMCPTemplates(pr problems, path string, v any, l mcpList, replied bool) {
	switch x := v.(type) {
	case string:
		if !strings.HasPrefix(x, "{{") || !strings.HasSuffix(x, "}}") {
			return
		}
		if g := mcpFillRE.FindStringSubmatch(x); g != nil {
			if n, _ := strconv.ParseInt(g[1], 10, 64); n > mcpMaxFill {
				pr.add(RuleArgs, path, "%q: fill makes at most %d bytes", x, mcpMaxFill)
			}
			return
		}
		g := mcpCopyRE.FindStringSubmatch(x)
		switch {
		case g == nil:
			pr.add(RuleArgs, path, "%q: a template is a whole value, {{message.<path>}}, {{reply.<path>}} or {{fill N}}; write other text without {{ and }} around it", x)
		case g[1] == "message" && !l.message:
			pr.add(RuleArgs, path, "%q copies from the message a rule matched, and these actions run on no message", x)
		case g[1] == "reply" && !replied:
			pr.add(RuleArgs, path, "%q copies from the client's reply to an earlier request action of the same list, and none comes before it", x)
		}
	case map[string]any:
		for _, k := range slices.Sorted(maps.Keys(x)) {
			checkMCPTemplates(pr, path+"."+k, x[k], l, replied)
		}
	case []any:
		for i, e := range x {
			checkMCPTemplates(pr, fmt.Sprintf("%s[%d]", path, i), e, l, replied)
		}
	}
}

func checkMCPActions(pr problems, path string, v any, l mcpList) {
	list, ok := v.([]any)
	if !ok {
		return
	}
	if len(list) == 0 {
		pr.add(RuleArgs, path, "the action list is empty")
	}
	answered, replied, ended := false, false, ""
	for i, e := range list {
		at := fmt.Sprintf("%s[%d]", path, i)
		a, ok := e.(map[string]any)
		if !ok {
			continue
		}
		if len(a) != 1 {
			pr.add(RuleArgs, at, "an action is a mapping with exactly one of %s", strings.Join(mcpActionKeys, ", "))
			continue
		}
		kind := slices.Sorted(maps.Keys(a))[0]
		val := a[kind]
		switch {
		case ended != "":
			pr.add(RuleArgs, at, "nothing can follow %s, which ends the list", ended)
		case answered && kind != "delay" && kind != "close":
			pr.add(RuleArgs, at, "only delay and close can follow the answer, since an answer over HTTP ends its stream")
		}
		switch kind {
		case "result", "error":
			if !l.answers {
				pr.add(RuleArgs, at, "%s answers a request, and these actions answer none", kind)
			}
			if answered {
				pr.add(RuleArgs, at, "the request is answered once")
			}
			answered = true
			walkData(pr, at+"."+kind, val)
			checkMCPTemplates(pr, at+"."+kind, val, l, replied)
		case "notify", "request":
			m, _ := val.(map[string]any)
			if method, ok := m["method"].(string); ok && literal(pr, at+"."+kind+".method", method) {
				switch {
				case !mcpMethodRE.MatchString(method):
					pr.add(RuleArgs, at+"."+kind+".method", "%q is not a method name (^[A-Za-z0-9_./-]{1,128}$)", method)
				case kind == "request" && strings.HasPrefix(method, mcpNotify):
					pr.add(RuleArgs, at+"."+kind+".method", "%s is a notification; send it with notify", method)
				}
			}
			walkData(pr, at+"."+kind+".params", m["params"])
			checkMCPTemplates(pr, at+"."+kind, m["params"], l, replied)
			if kind == "request" {
				replied = true
			}
		case "tools":
			if s, ok := val.(string); ok && literal(pr, at+".tools", s) && !idRE.MatchString(s) {
				pr.add(RuleArgs, at+".tools", "tools names a tool set of the sim's file (^[a-z][a-z0-9_]{0,62}$)")
			}
		case "delay":
			checkDuration(pr, at+".delay", val, MinDelay, MaxDelay, "200ms")
		case "hang", "close":
			if val != true {
				pr.add(RuleArgs, at+"."+kind, "%s takes true", kind)
			}
			if kind == "hang" && !l.answers {
				pr.add(RuleArgs, at, "hang leaves a request unanswered, and these actions answer no request")
			}
			ended = kind
		case "raw", "stderr":
			if s, ok := val.(string); ok {
				checkRefs(pr, at+"."+kind, s)
				if strings.ContainsAny(s, "\r\n") {
					pr.add(RuleArgs, at+"."+kind, "%s is one line; the relay ends it with a line break", kind)
				}
			}
		}
	}
}

func checkMCPRule(pr problems, path string, v any) {
	rl, ok := v.(map[string]any)
	if !ok {
		return
	}
	m, _ := rl["match"].(map[string]any)
	method, _ := m["method"].(string)
	if literal(pr, path+".match.method", m["method"]) && method != "" && !mcpMethodRE.MatchString(method) {
		pr.add(RuleArgs, path+".match.method", "%q is not a method name (^[A-Za-z0-9_./-]{1,128}$)", method)
	}
	walkData(pr, path+".match.params", m["params"])
	request := !strings.HasPrefix(method, mcpNotify)
	if rl["sse"] == true && !request {
		pr.add(RuleArgs, path+".sse", "sse: true answers a request with an event stream, and %s is a notification", method)
	}
	checkMCPActions(pr, path+".then", rl["then"], mcpList{message: true, answers: request})
	if list, ok := rl["then"].([]any); ok && request && method != "" && !slices.ContainsFunc(list, func(e any) bool {
		a, _ := e.(map[string]any)
		for _, k := range []string{"result", "error", "hang", "close"} {
			if _, has := a[k]; has {
				return true
			}
		}
		return false
	}) {
		pr.add(RuleArgs, path+".then", "a rule for request %s must answer it: give result or error, or hang to never answer, or close to end the session", method)
	}
}

func validateMCPScript(p protocol.ValidateParams) protocol.ValidateResult {
	r := protocol.ValidateResult{Kind: protocol.KindAct, Targets: []string{serversTarget}}
	pr := problems{&r}
	m, ok := modeArgs(pr, p, MCPScriptArgsSchema, ModeMCP, OpScript, "naming the server and what replaces its tool sets, on_initialized and on_message for a time, and what push sends its open sessions")
	if !ok {
		return r
	}
	if v, ok := m["server"].(string); ok {
		switch {
		case refs.Has(v):
			pr.add(RuleArgs, "$.with.server", "server takes a server id from the sim's file, not a reference, so the step's target is fixed")
		case !idRE.MatchString(v):
			pr.add(RuleArgs, "$.with.server", "server %q is not a server id (^[a-z][a-z0-9_]{0,62}$)", v)
		default:
			r.Targets = []string{serversTarget + "/" + v}
		}
	}
	if v, has := m["for"]; has {
		checkDuration(pr, "$.with.for", v, MinFor, MaxFor, "5m")
	}
	changes := false
	for _, k := range []string{"tool_sets", "on_initialized", "on_message", "push"} {
		if _, has := m[k]; has {
			changes = true
		}
	}
	if !changes {
		pr.add(RuleArgs, "$.with", "the script changes nothing; give tool_sets, on_initialized, on_message or push")
	}
	if sets, ok := m["tool_sets"].(map[string]any); ok {
		for _, name := range slices.Sorted(maps.Keys(sets)) {
			at := "$.with.tool_sets." + name
			if !idRE.MatchString(name) {
				pr.add(RuleArgs, at, "a tool set name must match ^[a-z][a-z0-9_]{0,62}$")
			}
			walkData(pr, at, sets[name])
		}
	}
	checkMCPActions(pr, "$.with.on_initialized", m["on_initialized"], mcpList{message: true})
	if l, ok := m["on_message"].([]any); ok {
		for i, e := range l {
			checkMCPRule(pr, fmt.Sprintf("$.with.on_message[%d]", i), e)
		}
	}
	checkMCPActions(pr, "$.with.push", m["push"], mcpList{})
	r.Refs = refs.NamesIn(p.Args)
	return r
}

func (d *Driver) mcpScript(ctx context.Context, p protocol.CallParams) (protocol.CallResult, error) {
	args, ok := p.Args.(map[string]any)
	if !ok {
		return protocol.CallResult{}, protocol.Lastingf(protocol.CauseInvalidRequest, "%s: with must be an object", RuleArgs)
	}
	server, _ := args["server"].(string)
	ttl, err := parseFor(args["for"])
	if err != nil {
		return protocol.CallResult{}, err
	}
	req := map[string]any{"ttl_ms": ttl.Milliseconds()}
	for k, v := range args {
		if k != "for" {
			req[k] = v
		}
	}
	pushed := ""
	if l, ok := args["push"].([]any); ok {
		pushed = fmt.Sprintf(", pushing %d actions to its open sessions", len(l))
	}
	return d.post(ctx, control{
		unasked: args["for"] == nil,
		op:      OpScript, path: ScriptsPath, noun: "script",
		target:  func(out map[string]any) string { return serversTarget + "/" + textOf(out, "server") },
		unknown: []string{"unknown_server"}, advice: "name a server the sim's file has, or add it there",
		summary: func(c controlResult) string {
			return fmt.Sprintf("script (server %s, for %s) -> script %s answers the server's sessions until %s%s, after entry %d", c.target, duration.Format(ttl), c.id, c.expiresAt, pushed, c.lastSeq)
		},
	}, req, "server "+server)
}
