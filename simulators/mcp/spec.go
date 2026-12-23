package simmcp

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"maps"
	"net/url"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/bezmoradi/proctor/protocol/fakerec"
	"proctor/simulators/simyaml"
)

const (
	MaxFile      = 8 << 20
	MaxServers   = 20
	MaxRules     = 100
	MaxActions   = 100
	MaxToolSets  = 20
	MaxListItems = 200
	MaxFill      = 256 << 20
	MinDelay     = time.Millisecond
	MaxDelay     = 10 * time.Minute
	ControlRoot  = "__proctor"
	notifyPrefix = "notifications/"
)

var (
	idRE       = regexp.MustCompile(`^[a-z][a-z0-9_]{0,62}$`)
	setRE      = regexp.MustCompile(`^[a-z][a-z0-9_]{0,62}$`)
	methodRE   = regexp.MustCompile(`^[A-Za-z0-9_./-]{1,128}$`)
	copyRE     = regexp.MustCompile(`^\{\{(message|reply)((?:\.[^.{}]+)*)\}\}$`)
	fillRE     = regexp.MustCompile(`^\{\{fill ([1-9][0-9]{0,9})\}\}$`)
	headerName = regexp.MustCompile("^[!#$%&'*+\\-.^_`|~0-9A-Za-z]+$")
)

var builtinRedacted = []string{"authorization", "proxy-authorization", "cookie", "set-cookie", "x-auth-token", "x-subject-token", "private-token", "x-api-key"}

var ActionKinds = []string{"result", "error", "notify", "request", "tools", "delay", "hang", "raw", "stderr", "close"}

type Action struct {
	Kind   string
	Value  any
	Fills  bool
	Copies bool
	Set    string
	Delay  time.Duration
	Text   string
}

type Rule struct {
	Method    string
	Params    any
	HasParams bool
	SSE       bool
	Then      []Action
}

type Behaviour struct {
	ToolSets      map[string][]any
	OnInitialized []Action
	OnMessage     []Rule
}

type Server struct {
	ID           string
	Path         string
	Info         map[string]any
	Capabilities map[string]any
	Instructions *string
	Resources    []any
	Prompts      []any
	Tools        string
	Behaviour
}

type File struct {
	Path          string
	SHA256        string
	Servers       []*Server
	byID          map[string]*Server
	redactHeaders map[string]bool
	redactPaths   [][]string
}

func (f *File) Server(id string) *Server { return f.byID[id] }

func (f *File) ids() string {
	ids := make([]string, len(f.Servers))
	for i, s := range f.Servers {
		ids[i] = s.ID
	}
	return strings.Join(ids, ", ")
}

func (f *File) byPath(p string) *Server {
	for _, s := range f.Servers {
		if s.Path != "" && s.Path == p {
			return s
		}
	}
	return nil
}

func Load(path string) (*File, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return nil, fmt.Errorf("%s is a symbolic link; name the file itself", path)
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("%s is not a regular file", path)
	}
	if info.Size() > MaxFile {
		return nil, fmt.Errorf("%s is larger than %d bytes", path, MaxFile)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	f, err := Parse(data)
	if err != nil {
		return nil, err
	}
	f.Path = path
	return f, nil
}

func Parse(data []byte) (*File, error) {
	sum := sha256.Sum256(data)
	doc, err := simyaml.ParseStrict(data)
	if err != nil {
		return nil, err
	}
	top := doc.Content[0]
	v, err := simyaml.NodeJSON(top)
	if err != nil {
		return nil, err
	}
	f, serr := build(v)
	if serr != nil {
		serr.Line = simyaml.LineOf(top, serr.At)
		return nil, serr
	}
	f.SHA256 = hex.EncodeToString(sum[:])
	return f, nil
}

func build(v any) (*File, *simyaml.SpecError) {
	top, err := simyaml.Object(v, nil, "the file", "version", "redact", "servers")
	if err != nil {
		return nil, err
	}
	if n, ok := top["version"].(json.Number); !ok || n.String() != "1" {
		return nil, simyaml.ErrAt(simyaml.Path{"version"}, "version must be 1")
	}
	f := &File{byID: map[string]*Server{}, redactHeaders: map[string]bool{}}
	for _, h := range builtinRedacted {
		f.redactHeaders[h] = true
	}
	if rv, ok := top["redact"]; ok {
		if err := f.buildRedact(rv); err != nil {
			return nil, err
		}
	}
	sv, ok := top["servers"]
	if !ok {
		return nil, simyaml.ErrAt(nil, "servers must list at least one server")
	}
	items, err := simyaml.List(sv, simyaml.Path{"servers"}, "servers", MaxServers)
	if err != nil {
		return nil, err
	}
	if len(items) == 0 {
		return nil, simyaml.ErrAt(simyaml.Path{"servers"}, "servers must list at least one server")
	}
	for i, item := range items {
		at := simyaml.Path{"servers", i}
		s, err := buildServer(item, at)
		if err != nil {
			return nil, err
		}
		if f.byID[s.ID] != nil {
			return nil, simyaml.ErrAt(at.Key("id"), "server id %q is used twice", s.ID)
		}
		if s.Path != "" && f.byPath(s.Path) != nil {
			return nil, simyaml.ErrAt(at.Key("path"), "path %s is server %s's too; each server has its own path", s.Path, f.byPath(s.Path).ID)
		}
		f.Servers = append(f.Servers, s)
		f.byID[s.ID] = s
	}
	return f, nil
}

func (f *File) buildRedact(v any) *simyaml.SpecError {
	at := simyaml.Path{"redact"}
	m, err := simyaml.Object(v, at, "redact", "headers", "json_paths")
	if err != nil {
		return err
	}
	names := func(key string) ([]string, *simyaml.SpecError) {
		raw, ok := m[key]
		if !ok {
			return nil, nil
		}
		l, err := simyaml.List(raw, at.Key(key), "redact."+key, 1000)
		if err != nil {
			return nil, err
		}
		out := make([]string, 0, len(l))
		for i, e := range l {
			s, err := simyaml.Text(e, at.Key(key).Index(i), "a name")
			if err != nil {
				return nil, err
			}
			if s == "" {
				return nil, simyaml.ErrAt(at.Key(key).Index(i), "a name must not be empty")
			}
			out = append(out, s)
		}
		return out, nil
	}
	hs, err := names("headers")
	if err != nil {
		return err
	}
	for i, h := range hs {
		if !headerName.MatchString(h) {
			return simyaml.ErrAt(at.Key("headers").Index(i), "%q is not a header name", h)
		}
		f.redactHeaders[strings.ToLower(h)] = true
	}
	ps, err := names("json_paths")
	if err != nil {
		return err
	}
	for i, p := range ps {
		parts := strings.Split(p, ".")
		if slices.Contains(parts, "") {
			return simyaml.ErrAt(at.Key("json_paths").Index(i), "%q must be names joined by dots, such as params.arguments.token", p)
		}
		if parts[0] != "params" && parts[0] != "result" && parts[0] != "error" {
			return simyaml.ErrAt(at.Key("json_paths").Index(i), "%q must start with params, result or error, the parts of a message the client sends that the sim keeps", p)
		}
		f.redactPaths = append(f.redactPaths, parts)
	}
	return nil
}

var serverKeys = []string{"id", "path", "info", "capabilities", "instructions", "resources", "prompts", "tool_sets", "tools", "on_initialized", "on_message"}

func buildServer(v any, at simyaml.Path) (*Server, *simyaml.SpecError) {
	m, err := simyaml.Object(v, at, "a server", serverKeys...)
	if err != nil {
		return nil, err
	}
	id, ok := m["id"].(string)
	if !ok || !idRE.MatchString(id) {
		return nil, simyaml.ErrAt(at.Key("id"), "a server needs an id matching ^[a-z][a-z0-9_]{0,62}$")
	}
	s := &Server{ID: id}
	if pv, has := m["path"]; has {
		p, err := simyaml.Text(pv, at.Key("path"), "path")
		if err != nil {
			return nil, err
		}
		if err := checkPath(p, at.Key("path")); err != nil {
			return nil, err
		}
		s.Path = p
	}
	iv, has := m["info"]
	if !has {
		return nil, simyaml.ErrAt(at, "server %s needs info, the serverInfo it answers initialize with, such as { name: notes, version: 1.0.0 }", id)
	}
	info, err := simyaml.Object(iv, at.Key("info"), "info", "name", "title", "version")
	if err != nil {
		return nil, err
	}
	for _, k := range []string{"name", "version"} {
		if t, ok := info[k].(string); !ok || t == "" {
			return nil, simyaml.ErrAt(at.Key("info").Key(k), "info.%s must be text that isn't empty", k)
		}
	}
	if t, has := info["title"]; has {
		if _, err := simyaml.Text(t, at.Key("info").Key("title"), "info.title"); err != nil {
			return nil, err
		}
	}
	s.Info = info
	if cv, has := m["capabilities"]; has {
		c, ok := cv.(map[string]any)
		if !ok {
			return nil, simyaml.ErrAt(at.Key("capabilities"), "capabilities must be a mapping, the server capabilities initialize answers with")
		}
		if err := literal(c, at.Key("capabilities")); err != nil {
			return nil, err
		}
		s.Capabilities = c
	}
	if iv, has := m["instructions"]; has {
		t, err := simyaml.Text(iv, at.Key("instructions"), "instructions")
		if err != nil {
			return nil, err
		}
		s.Instructions = &t
	}
	for _, k := range []string{"resources", "prompts"} {
		l, err := namedList(m[k], at.Key(k), k, k == "resources")
		if err != nil {
			return nil, err
		}
		if k == "resources" {
			s.Resources = l
		} else {
			s.Prompts = l
		}
	}
	b, err := parseBehaviour(m, at, s.Path != "", nil)
	if err != nil {
		return nil, err
	}
	s.Behaviour = b
	if tv, has := m["tools"]; has {
		name, err := simyaml.Text(tv, at.Key("tools"), "tools")
		if err != nil {
			return nil, err
		}
		if _, ok := b.ToolSets[name]; !ok {
			return nil, simyaml.ErrAt(at.Key("tools"), "tools names the tool set a session starts with, and tool_sets has no %q; it has %s", name, setNames(b.ToolSets))
		}
		s.Tools = name
	} else {
		switch len(b.ToolSets) {
		case 0:
		case 1:
			for name := range b.ToolSets {
				s.Tools = name
			}
		default:
			return nil, simyaml.ErrAt(at, "server %s has %d tool sets; give tools, the name of the one a session starts with", id, len(b.ToolSets))
		}
	}
	return s, nil
}

func setNames(sets map[string][]any) string {
	if len(sets) == 0 {
		return "none"
	}
	return strings.Join(slices.Sorted(maps.Keys(sets)), ", ")
}

func checkPath(p string, at simyaml.Path) *simyaml.SpecError {
	switch {
	case !strings.HasPrefix(p, "/"):
		return simyaml.ErrAt(at, "path %q must start with /", p)
	case strings.ContainsAny(p, "?#{}"):
		return simyaml.ErrAt(at, "path %q can't hold ?, #, { or }; a server answers at one path", p)
	}
	for _, c := range p {
		if c <= ' ' || c == 0x7f {
			return simyaml.ErrAt(at, "path %q holds a space or a control character; escape it", p)
		}
	}
	first, _, _ := strings.Cut(strings.TrimPrefix(p, "/"), "/")
	if u, err := url.PathUnescape(first); err != nil {
		return simyaml.ErrAt(at, "path %q is not a valid escaped path: %v", p, err)
	} else if u == ControlRoot {
		return simyaml.ErrAt(at, "path %q is under /%s/, which the sim keeps for its control API", p, ControlRoot)
	}
	return nil
}

func namedList(v any, at simyaml.Path, what string, uri bool) ([]any, *simyaml.SpecError) {
	if v == nil {
		return nil, nil
	}
	l, err := simyaml.List(v, at, what, MaxListItems)
	if err != nil {
		return nil, err
	}
	key := "name"
	if uri {
		key = "uri"
	}
	seen := map[string]bool{}
	for i, e := range l {
		m, ok := e.(map[string]any)
		if !ok {
			return nil, simyaml.ErrAt(at.Index(i), "each of %s must be a mapping", what)
		}
		name, ok := m[key].(string)
		if !ok || name == "" {
			return nil, simyaml.ErrAt(at.Index(i), "each of %s needs %s, text that isn't empty", what, key)
		}
		if seen[name] {
			return nil, simyaml.ErrAt(at.Index(i).Key(key), "%s %q is listed twice", key, name)
		}
		seen[name] = true
		if err := literal(e, at.Index(i)); err != nil {
			return nil, err
		}
	}
	return l, nil
}

func literal(v any, at simyaml.Path) *simyaml.SpecError {
	_, _, err := checkTemplates(v, at, false)
	return err
}

func parseBehaviour(m map[string]any, at simyaml.Path, http bool, fileSets map[string][]any) (Behaviour, *simyaml.SpecError) {
	var b Behaviour
	if v, ok := m["tool_sets"]; ok {
		sm, ok := v.(map[string]any)
		if !ok {
			return b, simyaml.ErrAt(at.Key("tool_sets"), "tool_sets must map set names to lists of tools")
		}
		if len(sm) > MaxToolSets {
			return b, simyaml.ErrAt(at.Key("tool_sets"), "tool_sets has %d sets; at most %d", len(sm), MaxToolSets)
		}
		b.ToolSets = map[string][]any{}
		for _, name := range slices.Sorted(maps.Keys(sm)) {
			if !setRE.MatchString(name) {
				return b, simyaml.ErrAt(at.Key("tool_sets").Key(name), "a tool set name must match ^[a-z][a-z0-9_]{0,62}$")
			}
			l, err := namedList(sm[name], at.Key("tool_sets").Key(name), "a tool set", false)
			if err != nil {
				return b, err
			}
			if l == nil {
				l = []any{}
			}
			b.ToolSets[name] = l
		}
		if fileSets != nil {
			for _, name := range slices.Sorted(maps.Keys(fileSets)) {
				if _, ok := b.ToolSets[name]; !ok {
					return b, simyaml.ErrAt(at.Key("tool_sets"), "tool_sets has no %q, which the file's server has, so a session that uses it would have no tools to list; give every set the file has (%s)", name, setNames(fileSets))
				}
			}
		}
	}
	sets := b.ToolSets
	if sets == nil {
		sets = fileSets
	}
	if v, ok := m["on_initialized"]; ok {
		acts, err := parseActions(v, at.Key("on_initialized"), actionContext{http: http, message: true})
		if err != nil {
			return b, err
		}
		b.OnInitialized = acts
	}
	if v, ok := m["on_message"]; ok {
		l, err := simyaml.List(v, at.Key("on_message"), "on_message", MaxRules)
		if err != nil {
			return b, err
		}
		for i, e := range l {
			r, err := parseRule(e, at.Key("on_message").Index(i), http)
			if err != nil {
				return b, err
			}
			b.OnMessage = append(b.OnMessage, r)
		}
	}
	return b, checkSets(b, at, sets)
}

func checkSets(b Behaviour, at simyaml.Path, sets map[string][]any) *simyaml.SpecError {
	if err := checkSwitches(b.OnInitialized, at.Key("on_initialized"), sets); err != nil {
		return err
	}
	for i, r := range b.OnMessage {
		if err := checkSwitches(r.Then, at.Key("on_message").Index(i).Key("then"), sets); err != nil {
			return err
		}
	}
	return nil
}

func checkSwitches(acts []Action, at simyaml.Path, sets map[string][]any) *simyaml.SpecError {
	for i, a := range acts {
		if a.Kind != "tools" {
			continue
		}
		if _, ok := sets[a.Set]; !ok {
			return simyaml.ErrAt(at.Index(i).Key("tools"), "tools switches to tool set %q, and tool_sets has none by that name; it has %s", a.Set, setNames(sets))
		}
	}
	return nil
}

func parseRule(v any, at simyaml.Path, http bool) (Rule, *simyaml.SpecError) {
	m, err := simyaml.Object(v, at, "a rule", "match", "sse", "then")
	if err != nil {
		return Rule{}, err
	}
	var r Rule
	mv, ok := m["match"]
	if !ok {
		return r, simyaml.ErrAt(at, "a rule needs match, with method and optional params")
	}
	mm, err := simyaml.Object(mv, at.Key("match"), "match", "method", "params")
	if err != nil {
		return r, err
	}
	method, ok := mm["method"].(string)
	if !ok || !methodRE.MatchString(method) {
		return r, simyaml.ErrAt(at.Key("match").Key("method"), "match.method must be the method the client sends, written out, such as tools/call")
	}
	r.Method = method
	if pv, has := mm["params"]; has {
		if _, ok := pv.(map[string]any); !ok {
			return r, simyaml.ErrAt(at.Key("match").Key("params"), "match.params must be a mapping; a message matches when its params hold every key it gives, with the same value")
		}
		if err := literal(pv, at.Key("match").Key("params")); err != nil {
			return r, err
		}
		r.Params, r.HasParams = pv, true
	}
	if sv, has := m["sse"]; has {
		b, ok := sv.(bool)
		if !ok {
			return r, simyaml.ErrAt(at.Key("sse"), "sse must be true or false")
		}
		if b && (strings.HasPrefix(method, notifyPrefix) || !http) {
			return r, simyaml.ErrAt(at.Key("sse"), "sse: true answers a request over HTTP with an event stream, and this rule answers a notification or a server that has no path")
		}
		r.SSE = b
	}
	tv, ok := m["then"]
	if !ok {
		return r, simyaml.ErrAt(at, "a rule needs then, the list of actions the sim takes")
	}
	request := !strings.HasPrefix(method, notifyPrefix)
	acts, err := parseActions(tv, at.Key("then"), actionContext{http: http, message: true, answers: request})
	if err != nil {
		return r, err
	}
	if request && !slices.ContainsFunc(acts, func(a Action) bool {
		return a.Kind == "result" || a.Kind == "error" || a.Kind == "hang" || a.Kind == "close"
	}) {
		return r, simyaml.ErrAt(at.Key("then"), "a rule for request %s must answer it: give result or error, or hang to never answer, or close to end the session", method)
	}
	r.Then = acts
	return r, nil
}

type actionContext struct {
	http    bool
	message bool
	answers bool
}

func parseActions(v any, at simyaml.Path, ctx actionContext) ([]Action, *simyaml.SpecError) {
	l, err := simyaml.List(v, at, "an action list", MaxActions)
	if err != nil {
		return nil, err
	}
	if len(l) == 0 {
		return nil, simyaml.ErrAt(at, "the action list is empty")
	}
	var out []Action
	answered, replied := false, false
	for i, e := range l {
		aat := at.Index(i)
		m, ok := e.(map[string]any)
		if !ok || len(m) != 1 {
			return nil, simyaml.ErrAt(aat, "an action is a mapping with exactly one of %s", strings.Join(ActionKinds, ", "))
		}
		var kind string
		for k := range m {
			kind = k
		}
		if !slices.Contains(ActionKinds, kind) {
			return nil, simyaml.ErrAt(aat.Key(kind), "unknown action (allowed: %s)", strings.Join(ActionKinds, ", "))
		}
		if i > 0 && (out[i-1].Kind == "hang" || out[i-1].Kind == "close") {
			return nil, simyaml.ErrAt(aat, "nothing can follow %s, which ends the list", out[i-1].Kind)
		}
		if answered && kind != "delay" && kind != "close" {
			return nil, simyaml.ErrAt(aat, "only delay and close can follow the answer, since an answer over HTTP ends its stream")
		}
		a, err := parseAction(kind, m[kind], aat.Key(kind), ctx, replied)
		if err != nil {
			return nil, err
		}
		switch kind {
		case "result", "error":
			if answered {
				return nil, simyaml.ErrAt(aat, "the request is answered once")
			}
			answered = true
		case "request":
			replied = true
		case "hang":
			if !ctx.answers {
				return nil, simyaml.ErrAt(aat, "hang leaves a request unanswered, and these actions answer no request")
			}
		}
		out = append(out, a)
	}
	return out, nil
}

func parseAction(kind string, v any, at simyaml.Path, ctx actionContext, replied bool) (Action, *simyaml.SpecError) {
	a := Action{Kind: kind}
	templated := func(val any) *simyaml.SpecError {
		fills, copies, err := checkTemplates(val, at, true)
		if err != nil {
			return err
		}
		if fills && fillTotal(val) > MaxFill {
			return simyaml.ErrAt(at, "its fills make %d bytes together; at most %d", fillTotal(val), MaxFill)
		}
		if copies {
			if ok, err := copiesAllowed(val, at, ctx.message, replied); !ok {
				return err
			}
		}
		a.Value, a.Fills, a.Copies = val, fills, copies
		return nil
	}
	switch kind {
	case "result":
		if !ctx.answers {
			return a, simyaml.ErrAt(at, "result answers a request, and these actions answer none")
		}
		return a, templated(v)
	case "error":
		if !ctx.answers {
			return a, simyaml.ErrAt(at, "error answers a request, and these actions answer none")
		}
		m, err := simyaml.Object(v, at, "error", "code", "message", "data")
		if err != nil {
			return a, err
		}
		if _, err := simyaml.Whole(m["code"], at.Key("code"), "error.code", -1<<31, 1<<31-1); err != nil {
			return a, err
		}
		if _, ok := m["message"].(string); !ok {
			return a, simyaml.ErrAt(at.Key("message"), "error.message must be text")
		}
		return a, templated(m)
	case "notify", "request":
		m, err := simyaml.Object(v, at, kind, "method", "params")
		if err != nil {
			return a, err
		}
		method, ok := m["method"].(string)
		if !ok || !methodRE.MatchString(method) {
			return a, simyaml.ErrAt(at.Key("method"), "%s.method must be a method name written out, such as %s", kind, map[string]string{"notify": "notifications/tools/list_changed", "request": "sampling/createMessage"}[kind])
		}
		if kind == "request" && strings.HasPrefix(method, notifyPrefix) {
			return a, simyaml.ErrAt(at.Key("method"), "%s is a notification; send it with notify", method)
		}
		if p, has := m["params"]; has {
			if _, ok := p.(map[string]any); !ok {
				return a, simyaml.ErrAt(at.Key("params"), "%s.params must be a mapping", kind)
			}
		}
		return a, templated(m)
	case "tools":
		s, ok := v.(string)
		if !ok || !setRE.MatchString(s) {
			return a, simyaml.ErrAt(at, "tools names the tool set the session switches to")
		}
		a.Set = s
	case "delay":
		d, err := simyaml.Duration(v, at, "delay", MinDelay, MaxDelay, "200ms")
		if err != nil {
			return a, err
		}
		a.Delay = d
	case "hang", "close":
		if v != true {
			return a, simyaml.ErrAt(at, "%s takes true", kind)
		}
	case "raw", "stderr":
		if ctx.http {
			return a, simyaml.ErrAt(at, "%s writes to the standard streams of the stdio relay, and this server has a path, so it is served over HTTP too; give the stdio server no path", kind)
		}
		s, err := simyaml.Text(v, at, kind)
		if err != nil {
			return a, err
		}
		if strings.ContainsAny(s, "\n\r") {
			return a, simyaml.ErrAt(at, "%s is one line; the relay ends it with a line break", kind)
		}
		a.Text = s
	}
	return a, nil
}

func copiesAllowed(v any, at simyaml.Path, message, replied bool) (bool, *simyaml.SpecError) {
	ok, bad := true, ""
	walkStrings(v, func(s string) {
		g := copyRE.FindStringSubmatch(s)
		if g == nil {
			return
		}
		if g[1] == "message" && !message || g[1] == "reply" && !replied {
			ok, bad = false, s
		}
	})
	if ok {
		return true, nil
	}
	if strings.HasPrefix(bad, "{{reply") {
		return false, simyaml.ErrAt(at, "%q copies from the client's reply to an earlier request action of the same list, and none comes before it", bad)
	}
	return false, simyaml.ErrAt(at, "%q copies from the message a rule matched, and these actions run on no message", bad)
}

func walkStrings(v any, f func(string)) {
	switch x := v.(type) {
	case string:
		f(x)
	case map[string]any:
		for _, e := range x {
			walkStrings(e, f)
		}
	case []any:
		for _, e := range x {
			walkStrings(e, f)
		}
	}
}

func checkTemplates(v any, at simyaml.Path, allowed bool) (bool, bool, *simyaml.SpecError) {
	switch x := v.(type) {
	case string:
		if !strings.HasPrefix(x, "{{") || !strings.HasSuffix(x, "}}") {
			return false, false, nil
		}
		fill := fillRE.FindStringSubmatch(x)
		isCopy := copyRE.MatchString(x)
		switch {
		case fill == nil && !isCopy:
			return false, false, simyaml.ErrAt(at, "%q: a template is a whole value, {{message.<path>}}, {{reply.<path>}} or {{fill N}}; write other text without {{ and }} around it", x)
		case !allowed:
			return false, false, simyaml.ErrAt(at, "%q: templates work only in an action", x)
		case fill != nil:
			n, _ := strconv.ParseInt(fill[1], 10, 64)
			if n > MaxFill {
				return false, false, simyaml.ErrAt(at, "%q: fill makes at most %d bytes", x, MaxFill)
			}
			return true, false, nil
		}
		return false, true, nil
	case map[string]any:
		fills, copies := false, false
		for _, k := range slices.Sorted(maps.Keys(x)) {
			f, c, err := checkTemplates(x[k], at.Key(k), allowed)
			if err != nil {
				return false, false, err
			}
			fills, copies = fills || f, copies || c
		}
		return fills, copies, nil
	case []any:
		fills, copies := false, false
		for i, e := range x {
			f, c, err := checkTemplates(e, at.Index(i), allowed)
			if err != nil {
				return false, false, err
			}
			fills, copies = fills || f, copies || c
		}
		return fills, copies, nil
	}
	return false, false, nil
}

func fillTotal(v any) int64 {
	var n int64
	walkStrings(v, func(s string) {
		if g := fillRE.FindStringSubmatch(s); g != nil {
			k, _ := strconv.ParseInt(g[1], 10, 64)
			n += k
		}
	})
	return n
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

func pick(root any, path string) any {
	cur := root
	for seg := range strings.SplitSeq(strings.TrimPrefix(path, "."), ".") {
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
}
