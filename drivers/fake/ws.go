package fake

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/bezmoradi/proctor/protocol"
	"github.com/bezmoradi/proctor/protocol/duration"
	"github.com/bezmoradi/proctor/protocol/pattern"
	"github.com/bezmoradi/proctor/protocol/refs"
)

const MaxReason = 123

var templateRE = regexp.MustCompile(`^\{\{message((?:\.[^.{}]+)*)\}\}$`)

var behaviourKeys = []string{"subprotocols", "on_open", "on_message", "close"}

var (
	frameSchema = obj(map[string]any{"json": true, "text": str, "binary": str, "delay": str})
	frames      = map[string]any{"type": "array", "items": frameSchema, "maxItems": 100}
	closeSchema = obj(map[string]any{"code": map[string]any{"type": "integer", "minimum": 1000, "maximum": 4999}, "reason": str, "delay": str}, "code")
	matchSchema = obj(map[string]any{
		"json":          true,
		"text":          map[string]any{"type": []string{"string", "object"}},
		"binary_frames": map[string]any{"type": "integer", "minimum": 1},
		"binary_bytes":  map[string]any{"type": "integer", "minimum": 1},
	})
	ruleSchema   = obj(map[string]any{"match": matchSchema, "reply": frames, "close": closeSchema}, "match")
	refuseSchema = obj(map[string]any{
		"status":  map[string]any{"type": "integer", "minimum": 400, "maximum": 599},
		"headers": map[string]any{"type": "object", "additionalProperties": str},
		"json":    true,
		"text":    str,
	}, "status")
)

var ScriptArgsSchema = argsOf(map[string]any{
	"route":        str,
	"for":          str,
	"subprotocols": map[string]any{"type": "array", "items": str, "maxItems": 20},
	"refuse":       refuseSchema,
	"on_open":      frames,
	"on_message":   map[string]any{"type": "array", "items": ruleSchema, "maxItems": 100},
	"close":        closeSchema,
}, "route")

func checkTemplates(pr problems, path string, v any, copyable bool) {
	switch x := v.(type) {
	case string:
		if !strings.HasPrefix(x, "{{") || !strings.HasSuffix(x, "}}") {
			return
		}
		switch {
		case !templateRE.MatchString(x):
			pr.add(RuleArgs, path, "%q: the only template is a whole value {{message.<path>}}, such as {{message.id}}; write other text without {{ and }} around it", x)
		case !copyable:
			pr.add(RuleArgs, path, "%q copies from the message a rule matched, so only a reply of a rule with match.json can hold it", x)
		}
	case map[string]any:
		for _, k := range slices.Sorted(maps.Keys(x)) {
			checkTemplates(pr, path+"."+k, x[k], copyable)
		}
	case []any:
		for i, e := range x {
			checkTemplates(pr, fmt.Sprintf("%s[%d]", path, i), e, copyable)
		}
	}
}

func checkFrames(pr problems, path string, v any, copyable bool) {
	l, _ := v.([]any)
	for i, e := range l {
		at := fmt.Sprintf("%s[%d]", path, i)
		f, ok := e.(map[string]any)
		if !ok {
			continue
		}
		n := 0
		for _, k := range []string{"json", "text", "binary"} {
			if _, has := f[k]; has {
				n++
			}
		}
		if n != 1 {
			pr.add(RuleArgs, at, "a frame needs exactly one of json, text and binary")
		}
		if j, has := f["json"]; has {
			walkData(pr, at+".json", j)
			checkTemplates(pr, at+".json", j, copyable)
		}
		if t, ok := f["text"].(string); ok {
			checkRefs(pr, at+".text", t)
		}
		if b, ok := f["binary"].(string); ok && literal(pr, at+".binary", b) {
			if _, err := base64.StdEncoding.DecodeString(b); err != nil {
				pr.add(RuleArgs, at+".binary", "binary must be standard base64 (RFC 4648, with padding): %v", err)
			}
		}
		if dl, has := f["delay"]; has {
			checkDuration(pr, at+".delay", dl, MinDelay, MaxDelay, "200ms")
		}
	}
}

func validCloseCode(code int64) bool {
	switch {
	case code == 1004 || code == 1005 || code == 1006:
		return false
	case code >= 1000 && code <= 1014, code >= 3000 && code <= 4999:
		return true
	}
	return false
}

func checkClose(pr problems, path string, v any) {
	c, ok := v.(map[string]any)
	if !ok {
		return
	}
	if literal(pr, path+".code", c["code"]) {
		if n, ok := c["code"].(json.Number); ok {
			if i, err := n.Int64(); err == nil && !validCloseCode(i) {
				pr.add(RuleArgs, path+".code", "a close code must be 1000 to 1014 (but not 1004, 1005 or 1006) or 3000 to 4999, not %d", i)
			}
		}
	}
	if s, ok := c["reason"].(string); ok {
		checkRefs(pr, path+".reason", s)
		if !refs.Has(s) && (len(s) > MaxReason || !utf8.ValidString(s)) {
			pr.add(RuleArgs, path+".reason", "a close reason is valid UTF-8 of at most %d bytes", MaxReason)
		}
	}
	if dl, has := c["delay"]; has {
		checkDuration(pr, path+".delay", dl, MinDelay, MaxDelay, "200ms")
	}
}

func checkRule(pr problems, path string, v any) {
	rl, ok := v.(map[string]any)
	if !ok {
		return
	}
	m, _ := rl["match"].(map[string]any)
	if _, has := rl["match"]; has && len(m) != 1 {
		pr.add(RuleArgs, path+".match", "match takes exactly one of json, text, binary_frames and binary_bytes")
	}
	_, isJSON := m["json"]
	if j, has := m["json"]; has {
		walkData(pr, path+".match.json", j)
	}
	switch t := m["text"].(type) {
	case string:
		checkRefs(pr, path+".match.text", t)
	case map[string]any:
		src, ok := t["matches"].(string)
		switch {
		case len(t) != 1 || !ok:
			pr.add(RuleArgs, path+".match.text", "match.text takes the exact text or { matches: <RE2> }")
		case literal(pr, path+".match.text.matches", src):
			if _, err := pattern.Written(src); err != nil {
				pr.add(RuleArgs, path+".match.text.matches", "invalid RE2 pattern: %v", err)
			}
		}
	}
	for _, k := range []string{"binary_frames", "binary_bytes"} {
		literal(pr, path+".match."+k, m[k])
	}
	_, hasReply := rl["reply"]
	_, hasClose := rl["close"]
	if !hasReply && !hasClose {
		pr.add(RuleArgs, path, "a rule needs reply, close or both")
	}
	checkFrames(pr, path+".reply", rl["reply"], isJSON)
	if hasClose {
		checkClose(pr, path+".close", rl["close"])
	}
}

func validateScript(p protocol.ValidateParams) protocol.ValidateResult {
	r := protocol.ValidateResult{Kind: protocol.KindAct, Targets: []string{routesTarget}}
	pr := problems{&r}
	m, ok := modeArgs(pr, p, ScriptArgsSchema, ModeWS, OpScript, "naming the route and how the sim answers it: refuse, or on_open, on_message and close")
	if !ok {
		return r
	}
	if v, ok := m["route"].(string); ok {
		switch {
		case refs.Has(v):
			pr.add(RuleArgs, "$.with.route", "route takes a route id from the route file, not a reference, so the step's target is fixed")
		case !idRE.MatchString(v):
			pr.add(RuleArgs, "$.with.route", "route %q is not a route id (^[a-z][a-z0-9_]{0,62}$)", v)
		default:
			r.Targets = []string{routesTarget + "/" + v}
		}
	}
	if v, has := m["for"]; has {
		checkDuration(pr, "$.with.for", v, MinFor, MaxFor, "5m")
	}
	if l, ok := m["subprotocols"].([]any); ok {
		for i, e := range l {
			at := fmt.Sprintf("$.with.subprotocols[%d]", i)
			if s, ok := e.(string); ok && literal(pr, at, s) && !headerNameRE.MatchString(s) {
				pr.add(RuleArgs, at, "%q is not a subprotocol name (an HTTP token)", s)
			}
		}
	}
	if rv, has := m["refuse"]; has {
		var others []string
		for _, k := range behaviourKeys {
			if _, ok := m[k]; ok {
				others = append(others, k)
			}
		}
		if len(others) > 0 {
			pr.add(RuleArgs, "$.with", "a refused handshake opens no connection, so refuse can't come with %s", strings.Join(others, ", "))
		}
		if rf, ok := rv.(map[string]any); ok {
			literal(pr, "$.with.refuse.status", rf["status"])
			_, hasJSON := rf["json"]
			_, hasText := rf["text"]
			if hasJSON && hasText {
				pr.add(RuleArgs, "$.with.refuse", "give json or text, not both")
			}
			if j, has := rf["json"]; has {
				walkData(pr, "$.with.refuse.json", j)
			}
			if t, ok := rf["text"].(string); ok {
				checkRefs(pr, "$.with.refuse.text", t)
			}
			if h, ok := rf["headers"].(map[string]any); ok {
				for _, name := range slices.Sorted(maps.Keys(h)) {
					at := "$.with.refuse.headers." + name
					lower := strings.ToLower(name)
					switch {
					case !headerNameRE.MatchString(name):
						pr.add(RuleArgs, at, "%q is not a header name", name)
					case lower == "content-length" || lower == "transfer-encoding" || lower == "connection" || lower == "upgrade" || strings.HasPrefix(lower, "sec-websocket-"):
						pr.add(RuleArgs, at, "a refusal can't set %s; the sim sets it", name)
					}
					if s, ok := h[name].(string); ok {
						checkRefs(pr, at, s)
						if strings.ContainsAny(s, "\r\n") {
							pr.add(RuleArgs, at, "the value holds a line break; write it on one line")
						}
					}
				}
			}
		}
	}
	checkFrames(pr, "$.with.on_open", m["on_open"], false)
	if l, ok := m["on_message"].([]any); ok {
		for i, e := range l {
			checkRule(pr, fmt.Sprintf("$.with.on_message[%d]", i), e)
		}
	}
	if c, has := m["close"]; has {
		checkClose(pr, "$.with.close", c)
	}
	r.Refs = refs.NamesIn(p.Args)
	return r
}

func (d *Driver) script(ctx context.Context, p protocol.CallParams) (protocol.CallResult, error) {
	args, ok := p.Args.(map[string]any)
	if !ok {
		return protocol.CallResult{}, protocol.Lastingf(protocol.CauseInvalidRequest, "%s: with must be an object", RuleArgs)
	}
	route, _ := args["route"].(string)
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
	how := "answers"
	if _, refused := args["refuse"]; refused {
		how = "refuses"
	}
	return d.post(ctx, control{
		unasked: args["for"] == nil,
		op:      OpScript, path: ScriptsPath, noun: "script",
		target:  func(out map[string]any) string { return routesTarget + "/" + textOf(out, "route") },
		unknown: []string{"unknown_route"}, advice: "name a route the sim's route file has, or add it there",
		summary: func(c controlResult) string {
			return fmt.Sprintf("script (route %s, for %s) -> script %s %s new sessions until %s, after session %d", c.target, duration.Format(ttl), c.id, how, c.expiresAt, c.lastSeq)
		},
	}, req, "route "+route)
}
