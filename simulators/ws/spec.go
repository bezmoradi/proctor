package simws

import (
	"encoding/base64"
	"encoding/json"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/bezmoradi/proctor/protocol/fakerec"
	"github.com/bezmoradi/proctor/protocol/pattern"
	"proctor/simulators/simyaml"
)

const (
	MinDelay      = time.Millisecond
	MaxDelay      = 10 * time.Minute
	MaxFrames     = 100
	MaxRules      = 100
	MaxFrameBytes = 1 << 20
	MaxReason     = 123
	MaxProtocols  = 20
)

var (
	idRE         = regexp.MustCompile(`^[a-z][a-z0-9_]{0,62}$`)
	paramRE      = regexp.MustCompile(`^\{([A-Za-z_][A-Za-z0-9_]*)\}$`)
	headerNameRE = regexp.MustCompile("^[!#$%&'*+\\-.^_`|~0-9A-Za-z]+$")
	templateRE   = regexp.MustCompile(`^\{\{message((?:\.[^.{}]+)*)\}\}$`)
)

var forbiddenRefuseHeaders = map[string]bool{"content-length": true, "transfer-encoding": true, "connection": true, "upgrade": true}

type Frame struct {
	Kind  string
	JSON  any
	Data  []byte
	Delay time.Duration
	Copy  bool
}

type CloseSpec struct {
	Code   int
	Reason string
	Delay  time.Duration
}

type ValueMatch struct {
	Name  string
	Exact string
	re    *regexp.Regexp
	Src   string
}

func (v ValueMatch) Any(values []string) bool {
	for _, s := range values {
		if v.re != nil && v.re.MatchString(s) || v.re == nil && s == v.Exact {
			return true
		}
	}
	return false
}

type Rule struct {
	HasJSON      bool
	JSON         any
	Text         *ValueMatch
	BinaryFrames int
	BinaryBytes  int
	Reply        []Frame
	Close        *CloseSpec
}

type Refuse struct {
	Status      int
	Headers     [][2]string
	Body        []byte
	ContentType string
}

type Behaviour struct {
	Subprotocols []string
	Refuse       *Refuse
	OnOpen       []Frame
	OnMessage    []Rule
	Close        *CloseSpec
}

var BehaviourKeys = []string{"subprotocols", "refuse", "on_open", "on_message", "close"}

func ParseBehaviour(m map[string]any, at simyaml.Path) (Behaviour, *simyaml.SpecError) {
	var b Behaviour
	if v, ok := m["subprotocols"]; ok {
		l, err := simyaml.List(v, at.Key("subprotocols"), "subprotocols", MaxProtocols)
		if err != nil {
			return b, err
		}
		for i, e := range l {
			s, err := simyaml.Text(e, at.Key("subprotocols").Index(i), "a subprotocol")
			if err != nil {
				return b, err
			}
			if !headerNameRE.MatchString(s) {
				return b, simyaml.ErrAt(at.Key("subprotocols").Index(i), "%q is not a subprotocol name (an HTTP token)", s)
			}
			if slices.Contains(b.Subprotocols, s) {
				return b, simyaml.ErrAt(at.Key("subprotocols").Index(i), "%q is listed twice", s)
			}
			b.Subprotocols = append(b.Subprotocols, s)
		}
	}
	if v, ok := m["refuse"]; ok {
		for _, k := range []string{"subprotocols", "on_open", "on_message", "close"} {
			if _, has := m[k]; has {
				return b, simyaml.ErrAt(at.Key(k), "a refused handshake opens no connection, so it takes no subprotocols, on_open, on_message or close")
			}
		}
		r, err := parseRefuse(v, at.Key("refuse"))
		if err != nil {
			return b, err
		}
		b.Refuse = r
		return b, nil
	}
	if v, ok := m["on_open"]; ok {
		fs, err := parseFrames(v, at.Key("on_open"), false)
		if err != nil {
			return b, err
		}
		b.OnOpen = fs
	}
	if v, ok := m["on_message"]; ok {
		l, err := simyaml.List(v, at.Key("on_message"), "on_message", MaxRules)
		if err != nil {
			return b, err
		}
		for i, e := range l {
			r, err := parseRule(e, at.Key("on_message").Index(i))
			if err != nil {
				return b, err
			}
			b.OnMessage = append(b.OnMessage, r)
		}
	}
	if v, ok := m["close"]; ok {
		c, err := parseClose(v, at.Key("close"), true)
		if err != nil {
			return b, err
		}
		b.Close = c
	}
	return b, nil
}

func parseRefuse(v any, at simyaml.Path) (*Refuse, *simyaml.SpecError) {
	m, err := simyaml.Object(v, at, "refuse", "status", "headers", "json", "text")
	if err != nil {
		return nil, err
	}
	sv, ok := m["status"]
	if !ok {
		return nil, simyaml.ErrAt(at, "refuse needs status, from 400 to 599")
	}
	status, err := simyaml.Whole(sv, at.Key("status"), "refuse.status", 400, 599)
	if err != nil {
		return nil, err
	}
	r := &Refuse{Status: status}
	if hv, ok := m["headers"]; ok {
		hm, ok := hv.(map[string]any)
		if !ok {
			return nil, simyaml.ErrAt(at.Key("headers"), "headers must be a mapping of names to text")
		}
		for _, name := range slices.Sorted(maps.Keys(hm)) {
			hat := at.Key("headers").Key(name)
			switch {
			case !headerNameRE.MatchString(name):
				return nil, simyaml.ErrAt(hat, "%q is not a header name", name)
			case forbiddenRefuseHeaders[strings.ToLower(name)] || strings.HasPrefix(strings.ToLower(name), "sec-websocket-"):
				return nil, simyaml.ErrAt(hat, "a refusal can't set %s; the sim sets it", name)
			}
			s, err := simyaml.Text(hm[name], hat, "a header value")
			if err != nil {
				return nil, err
			}
			if strings.ContainsAny(s, "\r\n") {
				return nil, simyaml.ErrAt(hat, "the value holds a line break")
			}
			r.Headers = append(r.Headers, [2]string{name, s})
		}
	}
	_, hasJSON := m["json"]
	_, hasText := m["text"]
	switch {
	case hasJSON && hasText:
		return nil, simyaml.ErrAt(at, "give json or text, not both")
	case hasJSON:
		b, merr := json.Marshal(m["json"])
		if merr != nil {
			return nil, simyaml.ErrAt(at.Key("json"), "%v", merr)
		}
		r.Body, r.ContentType = b, "application/json"
	case hasText:
		s, err := simyaml.Text(m["text"], at.Key("text"), "text")
		if err != nil {
			return nil, err
		}
		r.Body, r.ContentType = []byte(s), "text/plain; charset=utf-8"
	}
	return r, nil
}

func parseFrames(v any, at simyaml.Path, copyable bool) ([]Frame, *simyaml.SpecError) {
	l, err := simyaml.List(v, at, "a frame list", MaxFrames)
	if err != nil {
		return nil, err
	}
	out := make([]Frame, 0, len(l))
	for i, e := range l {
		f, err := parseFrame(e, at.Index(i), copyable)
		if err != nil {
			return nil, err
		}
		out = append(out, f)
	}
	return out, nil
}

func parseFrame(v any, at simyaml.Path, copyable bool) (Frame, *simyaml.SpecError) {
	m, err := simyaml.Object(v, at, "a frame", "json", "text", "binary", "delay")
	if err != nil {
		return Frame{}, err
	}
	var f Frame
	n := 0
	for _, k := range []string{"json", "text", "binary"} {
		if _, ok := m[k]; ok {
			f.Kind = k
			n++
		}
	}
	if n != 1 {
		return Frame{}, simyaml.ErrAt(at, "a frame needs exactly one of json, text and binary")
	}
	switch f.Kind {
	case "json":
		f.JSON = m["json"]
		uses, terr := checkTemplates(f.JSON, at.Key("json"), copyable)
		if terr != nil {
			return Frame{}, terr
		}
		f.Copy = uses
		b, merr := json.Marshal(f.JSON)
		if merr != nil {
			return Frame{}, simyaml.ErrAt(at.Key("json"), "%v", merr)
		}
		f.Data = b
	case "text":
		s, err := simyaml.Text(m["text"], at.Key("text"), "text")
		if err != nil {
			return Frame{}, err
		}
		if !utf8.ValidString(s) {
			return Frame{}, simyaml.ErrAt(at.Key("text"), "a text frame must be valid UTF-8; send other bytes as binary")
		}
		f.Data = []byte(s)
	case "binary":
		s, err := simyaml.Text(m["binary"], at.Key("binary"), "binary")
		if err != nil {
			return Frame{}, err
		}
		b, derr := base64.StdEncoding.DecodeString(s)
		if derr != nil {
			return Frame{}, simyaml.ErrAt(at.Key("binary"), "binary must be standard base64 (RFC 4648, with padding): %v", derr)
		}
		f.Data = b
	}
	if len(f.Data) > MaxFrameBytes {
		return Frame{}, simyaml.ErrAt(at, "the frame is %d bytes; at most %d", len(f.Data), MaxFrameBytes)
	}
	if d, ok := m["delay"]; ok {
		dl, err := simyaml.Duration(d, at.Key("delay"), "delay", MinDelay, MaxDelay, "200ms")
		if err != nil {
			return Frame{}, err
		}
		f.Delay = dl
	}
	return f, nil
}

func checkTemplates(v any, at simyaml.Path, copyable bool) (bool, *simyaml.SpecError) {
	switch x := v.(type) {
	case string:
		if !strings.HasPrefix(x, "{{") || !strings.HasSuffix(x, "}}") {
			return false, nil
		}
		if !templateRE.MatchString(x) {
			return false, simyaml.ErrAt(at, "%q: the only template is a whole value {{message.<path>}}, such as {{message.id}}; write other text without {{ and }} around it", x)
		}
		if !copyable {
			return false, simyaml.ErrAt(at, "%q copies from the message a rule matched, so only a reply of a rule with match.json can hold it", x)
		}
		return true, nil
	case map[string]any:
		uses := false
		for _, k := range slices.Sorted(maps.Keys(x)) {
			u, err := checkTemplates(x[k], at.Key(k), copyable)
			if err != nil {
				return false, err
			}
			uses = uses || u
		}
		return uses, nil
	case []any:
		uses := false
		for i, e := range x {
			u, err := checkTemplates(e, at.Index(i), copyable)
			if err != nil {
				return false, err
			}
			uses = uses || u
		}
		return uses, nil
	}
	return false, nil
}

func ValidCloseCode(code int) bool {
	switch {
	case code == 1004 || code == 1005 || code == 1006:
		return false
	case code >= 1000 && code <= 1014, code >= 3000 && code <= 4999:
		return true
	}
	return false
}

func parseClose(v any, at simyaml.Path, delay bool) (*CloseSpec, *simyaml.SpecError) {
	keys := []string{"code", "reason"}
	if delay {
		keys = append(keys, "delay")
	}
	m, err := simyaml.Object(v, at, "close", keys...)
	if err != nil {
		return nil, err
	}
	cv, ok := m["code"]
	if !ok {
		return nil, simyaml.ErrAt(at, "close needs code")
	}
	code, err := simyaml.Whole(cv, at.Key("code"), "close.code", 1000, 4999)
	if err != nil || !ValidCloseCode(code) {
		return nil, simyaml.ErrAt(at.Key("code"), "a close code must be 1000 to 1014 (but not 1004, 1005 or 1006) or 3000 to 4999")
	}
	c := &CloseSpec{Code: code}
	if rv, ok := m["reason"]; ok {
		s, err := simyaml.Text(rv, at.Key("reason"), "close.reason")
		if err != nil {
			return nil, err
		}
		if len(s) > MaxReason || !utf8.ValidString(s) {
			return nil, simyaml.ErrAt(at.Key("reason"), "a close reason is valid UTF-8 of at most %d bytes", MaxReason)
		}
		c.Reason = s
	}
	if dv, ok := m["delay"]; ok {
		d, err := simyaml.Duration(dv, at.Key("delay"), "close.delay", MinDelay, MaxDelay, "200ms")
		if err != nil {
			return nil, err
		}
		c.Delay = d
	}
	return c, nil
}

func parseRule(v any, at simyaml.Path) (Rule, *simyaml.SpecError) {
	m, err := simyaml.Object(v, at, "a rule", "match", "reply", "close")
	if err != nil {
		return Rule{}, err
	}
	var r Rule
	mv, ok := m["match"]
	if !ok {
		return r, simyaml.ErrAt(at, "a rule needs match, with one of json, text, binary_frames and binary_bytes")
	}
	mm, err := simyaml.Object(mv, at.Key("match"), "match", "json", "text", "binary_frames", "binary_bytes")
	if err != nil {
		return r, err
	}
	if len(mm) != 1 {
		return r, simyaml.ErrAt(at.Key("match"), "match takes exactly one of json, text, binary_frames and binary_bytes")
	}
	switch {
	case hasKey(mm, "json"):
		r.HasJSON, r.JSON = true, mm["json"]
	case hasKey(mm, "text"):
		vm, err := parseValueMatch(mm["text"], at.Key("match").Key("text"), "match.text")
		if err != nil {
			return r, err
		}
		r.Text = &vm
	case hasKey(mm, "binary_frames"):
		n, err := simyaml.Whole(mm["binary_frames"], at.Key("match").Key("binary_frames"), "match.binary_frames", 1, 1<<31-1)
		if err != nil {
			return r, err
		}
		r.BinaryFrames = n
	case hasKey(mm, "binary_bytes"):
		n, err := simyaml.Whole(mm["binary_bytes"], at.Key("match").Key("binary_bytes"), "match.binary_bytes", 1, 1<<53)
		if err != nil {
			return r, err
		}
		r.BinaryBytes = n
	}
	if rv, ok := m["reply"]; ok {
		fs, err := parseFrames(rv, at.Key("reply"), r.HasJSON)
		if err != nil {
			return r, err
		}
		r.Reply = fs
	}
	if cv, ok := m["close"]; ok {
		c, err := parseClose(cv, at.Key("close"), true)
		if err != nil {
			return r, err
		}
		r.Close = c
	}
	if len(r.Reply) == 0 && r.Close == nil {
		return r, simyaml.ErrAt(at, "a rule needs reply, close or both")
	}
	return r, nil
}

func parseValueMatch(v any, at simyaml.Path, what string) (ValueMatch, *simyaml.SpecError) {
	switch x := v.(type) {
	case string:
		return ValueMatch{Exact: x}, nil
	case map[string]any:
		if len(x) == 1 {
			if src, ok := x["matches"].(string); ok {
				re, err := pattern.Whole(src)
				if err != nil {
					return ValueMatch{}, simyaml.ErrAt(at.Key("matches"), "invalid RE2 pattern: %v", err)
				}
				return ValueMatch{re: re, Src: src}, nil
			}
		}
	}
	return ValueMatch{}, simyaml.ErrAt(at, "%s: give the exact text or { matches: <RE2> }", what)
}

func hasKey(m map[string]any, k string) bool {
	_, ok := m[k]
	return ok
}

func Subset(want, got any) bool {
	if w, ok := want.(map[string]any); ok {
		g, ok := got.(map[string]any)
		if !ok {
			return false
		}
		for k, wv := range w {
			gv, ok := g[k]
			if !ok || !Subset(wv, gv) {
				return false
			}
		}
		return true
	}
	return fakerec.JSONEqual(want, got)
}

func expand(v any, msg any) any {
	switch x := v.(type) {
	case string:
		g := templateRE.FindStringSubmatch(x)
		if g == nil {
			return x
		}
		cur := msg
		for seg := range strings.SplitSeq(strings.TrimPrefix(g[1], "."), ".") {
			if seg == "" {
				break
			}
			switch c := cur.(type) {
			case map[string]any:
				cur = c[seg]
			case []any:
				i, err := strconv.Atoi(seg)
				if err != nil || i < 0 || i >= len(c) {
					return nil
				}
				cur = c[i]
			default:
				return nil
			}
		}
		return cur
	case map[string]any:
		out := make(map[string]any, len(x))
		for k, e := range x {
			out[k] = expand(e, msg)
		}
		return out
	case []any:
		out := make([]any, len(x))
		for i, e := range x {
			out[i] = expand(e, msg)
		}
		return out
	}
	return v
}
