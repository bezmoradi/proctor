package wsstub

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"regexp"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/bezmoradi/proctor/protocol"
	"github.com/bezmoradi/proctor/protocol/refs"
	"github.com/bezmoradi/proctor/protocol/schema"
)

const (
	MinDelay   = time.Millisecond
	MaxDelay   = 10 * time.Minute
	MinFor     = time.Second
	MaxFor     = time.Hour
	DefaultFor = 10 * time.Minute
	MaxReason  = 123
	rule01     = "WSSTUB-01"
)

var (
	headerNameRE = regexp.MustCompile("^[!#$%&'*+\\-.^_`|~0-9A-Za-z]+$")
	varName      = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*(\.[A-Za-z_][A-Za-z0-9_]*)?$`)
	secretRE     = regexp.MustCompile(`^secret\.`)
	templateRE   = regexp.MustCompile(`^\{\{message((?:\.[^.{}]+)*)\}\}$`)
)

var behaviourKeys = []string{"subprotocols", "on_open", "on_message", "close"}

func obj(props map[string]any, required ...string) map[string]any {
	s := map[string]any{"type": "object", "properties": props, "additionalProperties": false}
	if len(required) > 0 {
		s["required"] = required
	}
	return s
}

var (
	str         = map[string]any{"type": "string"}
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

var ScriptArgsSchema = obj(map[string]any{
	"route":        str,
	"for":          str,
	"subprotocols": map[string]any{"type": "array", "items": str, "maxItems": 20},
	"refuse":       refuseSchema,
	"on_open":      frames,
	"on_message":   map[string]any{"type": "array", "items": ruleSchema, "maxItems": 100},
	"close":        closeSchema,
}, "route")

var ScriptFactSchema = obj(map[string]any{
	"id":         str,
	"route":      str,
	"active":     map[string]any{"type": "boolean"},
	"expires_at": str,
	"last_seq":   map[string]any{"type": "integer", "minimum": 0},
}, "id", "route", "active", "expires_at", "last_seq")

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
			pr.add(rule01, path, "${%s} can't be used with the wsstub driver: the sim's session log and the report would hold it", n)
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

func checkTemplates(pr problems, path string, v any, copyable bool) {
	switch x := v.(type) {
	case string:
		if !strings.HasPrefix(x, "{{") || !strings.HasSuffix(x, "}}") {
			return
		}
		switch {
		case !templateRE.MatchString(x):
			pr.add(rule01, path, "%q: the only template is a whole value {{message.<path>}}, such as {{message.id}}; write other text without {{ and }} around it", x)
		case !copyable:
			pr.add(rule01, path, "%q copies from the message a rule matched, so only a reply of a rule with match.json can hold it", x)
		}
	case map[string]any:
		for _, k := range sortedKeys(x) {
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
			pr.add(rule01, at, "a frame needs exactly one of json, text and binary")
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
				pr.add(rule01, at+".binary", "binary must be standard base64 (RFC 4648, with padding): %v", err)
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
				pr.add(rule01, path+".code", "a close code must be 1000 to 1014 (but not 1004, 1005 or 1006) or 3000 to 4999, not %d", i)
			}
		}
	}
	if s, ok := c["reason"].(string); ok {
		checkRefs(pr, path+".reason", s)
		if !refs.Has(s) && (len(s) > MaxReason || !utf8.ValidString(s)) {
			pr.add(rule01, path+".reason", "a close reason is valid UTF-8 of at most %d bytes", MaxReason)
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
		pr.add(rule01, path+".match", "match takes exactly one of json, text, binary_frames and binary_bytes")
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
			pr.add(rule01, path+".match.text", "match.text takes the exact text or { matches: <RE2> }")
		case literal(pr, path+".match.text.matches", src):
			if _, err := regexp.Compile(`^(?:` + src + `)$`); err != nil {
				pr.add(rule01, path+".match.text.matches", "invalid RE2 pattern: %v", err)
			}
		}
	}
	for _, k := range []string{"binary_frames", "binary_bytes"} {
		literal(pr, path+".match."+k, m[k])
	}
	_, hasReply := rl["reply"]
	_, hasClose := rl["close"]
	if !hasReply && !hasClose {
		pr.add(rule01, path, "a rule needs reply, close or both")
	}
	checkFrames(pr, path+".reply", rl["reply"], isJSON)
	if hasClose {
		checkClose(pr, path+".close", rl["close"])
	}
}

func validateScript(p protocol.ValidateParams) protocol.ValidateResult {
	r := protocol.ValidateResult{Kind: protocol.KindAct, Targets: []string{RoutesTarget}}
	pr := problems{&r}
	m, ok := p.Args.(map[string]any)
	if !ok {
		pr.add("EXE-01", "$.with", "with must be an object naming the route and how the sim answers it: refuse, or on_open, on_message and close")
		return r
	}
	for _, msg := range schema.Check(ScriptArgsSchema, m, schema.AllowRefs) {
		pr.add("EXE-01", "$.with", "%s", msg)
	}
	if v, ok := m["route"].(string); ok {
		switch {
		case refs.Has(v):
			pr.add(rule01, "$.with.route", "route takes a route id from the route file, not a reference, so the step's target is fixed")
		case !idRE.MatchString(v):
			pr.add(rule01, "$.with.route", "route %q is not a route id (^[a-z][a-z0-9_]{0,62}$)", v)
		default:
			r.Targets = []string{routeTarget(v)}
		}
	}
	if v, has := m["for"]; has {
		checkDuration(pr, "$.with.for", v, MinFor, MaxFor, "5m")
	}
	if l, ok := m["subprotocols"].([]any); ok {
		for i, e := range l {
			at := fmt.Sprintf("$.with.subprotocols[%d]", i)
			if s, ok := e.(string); ok && literal(pr, at, s) && !headerNameRE.MatchString(s) {
				pr.add(rule01, at, "%q is not a subprotocol name (an HTTP token)", s)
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
			pr.add(rule01, "$.with", "a refused handshake opens no connection, so refuse can't come with %s", strings.Join(others, ", "))
		}
		if rf, ok := rv.(map[string]any); ok {
			literal(pr, "$.with.refuse.status", rf["status"])
			_, hasJSON := rf["json"]
			_, hasText := rf["text"]
			if hasJSON && hasText {
				pr.add(rule01, "$.with.refuse", "give json or text, not both")
			}
			if j, has := rf["json"]; has {
				walkData(pr, "$.with.refuse.json", j)
			}
			if t, ok := rf["text"].(string); ok {
				checkRefs(pr, "$.with.refuse.text", t)
			}
			if h, ok := rf["headers"].(map[string]any); ok {
				for _, name := range sortedKeys(h) {
					at := "$.with.refuse.headers." + name
					lower := strings.ToLower(name)
					switch {
					case !headerNameRE.MatchString(name):
						pr.add(rule01, at, "%q is not a header name", name)
					case lower == "content-length" || lower == "transfer-encoding" || lower == "connection" || lower == "upgrade" || strings.HasPrefix(lower, "sec-websocket-"):
						pr.add(rule01, at, "a refusal can't set %s; the sim sets it", name)
					}
					if s, ok := h[name].(string); ok {
						checkRefs(pr, at, s)
						if strings.ContainsAny(s, "\r\n") {
							pr.add(rule01, at, "the value holds a line break; write it on one line")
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
	start := time.Now()
	args, ok := p.Args.(map[string]any)
	if !ok {
		return protocol.CallResult{}, protocol.Lastingf(protocol.CauseInvalidRequest, "%s: with must be an object", rule01)
	}
	route, _ := args["route"].(string)
	req := map[string]any{"ttl_ms": DefaultFor.Milliseconds()}
	for k, v := range args {
		if k != "for" {
			req[k] = v
		}
	}
	ttl := DefaultFor
	if s, ok := args["for"].(string); ok {
		dur, err := time.ParseDuration(s)
		if err != nil || dur < MinFor || dur > MaxFor {
			return protocol.CallResult{}, protocol.Lastingf(protocol.CauseInvalidRequest, "%s: for %q must be a duration from 1s to 1h", rule01, s)
		}
		ttl = dur
		req["ttl_ms"] = dur.Milliseconds()
	}
	payload, err := json.Marshal(req)
	if err != nil {
		return protocol.CallResult{}, protocol.Lastingf(protocol.CauseInvalidRequest, "script: %v", err)
	}
	status, body, err := d.do(ctx, http.MethodPost, ScriptsPath, payload)
	if err != nil {
		return protocol.CallResult{}, err
	}
	se := readSimError(body)
	switch {
	case status == http.StatusConflict && se.Script != nil:
		return protocol.CallResult{}, protocol.Lastingf(protocol.CauseInvalidRequest, "WSSTUB-03: route %s already has the active script %s, which expires at %s; a script an earlier scenario or run left behind blocks a new one until it expires or is deleted with DELETE %s/%s", route, se.Script.ID, se.Script.ExpiresAt, ScriptsPath, se.Script.ID)
	case status == http.StatusNotFound && se.Code == "unknown_route":
		return protocol.CallResult{}, protocol.Lastingf(protocol.CauseInvalidRequest, "WSSTUB-02: %s; name a route the sim's route file has, or add it there", se.Error)
	case status == http.StatusNotFound:
		return protocol.CallResult{}, protocol.Lastingf(protocol.CauseUnreadableResponse, "POST %s answered 404; the endpoint must be %s", ScriptsPath, SimName)
	case status == http.StatusBadRequest:
		return protocol.CallResult{}, protocol.Lastingf(protocol.CauseInvalidRequest, "%s: the sim refused the script: %s", rule01, se.Error)
	case status != http.StatusCreated:
		return protocol.CallResult{}, protocol.Errorf(protocol.CauseUnreadableResponse, "POST %s answered %d: %s", ScriptsPath, status, se.Error)
	}
	var out struct {
		ID        string  `json:"id"`
		Route     string  `json:"route"`
		ExpiresAt string  `json:"expires_at"`
		LastSeq   *uint64 `json:"last_seq"`
	}
	if err := json.Unmarshal(body, &out); err != nil || out.ID == "" || out.LastSeq == nil {
		return protocol.CallResult{}, protocol.Errorf(protocol.CauseUnreadableResponse, "POST %s: the answer is not a script from %s", ScriptsPath, SimName)
	}
	d.open[out.ID] = out.Route
	how := "answers"
	if _, refused := args["refuse"]; refused {
		how = "refuses"
	}
	return protocol.CallResult{
		Fact:   map[string]any{"id": out.ID, "route": out.Route, "active": true, "expires_at": out.ExpiresAt, "last_seq": *out.LastSeq},
		Handle: out.ID,
		Evidence: protocol.Evidence{
			Summary:        fmt.Sprintf("script (route %s, for %s) -> script %s %s new sessions until %s, after session %d", out.Route, short(ttl), out.ID, how, out.ExpiresAt, *out.LastSeq),
			RequestExcerpt: "POST " + ScriptsPath + "\n" + string(payload),
			DurationMS:     time.Since(start).Milliseconds(),
		},
	}, nil
}
