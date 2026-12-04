package simws

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/url"
	"os"
	"strconv"
	"strings"

	"go.yaml.in/yaml/v3"
)

const (
	MaxRouteFile = 8 << 20
	MaxRoutes    = 100
	ControlRoot  = "__proctor"
)

var builtinRedacted = []string{"authorization", "proxy-authorization", "cookie", "set-cookie", "x-auth-token", "x-subject-token", "private-token", "x-api-key"}

type segment struct {
	lit   string
	param bool
}

type Route struct {
	ID      string
	Path    string
	segs    []segment
	query   []ValueMatch
	headers []ValueMatch
	Behaviour
}

type Routes struct {
	File          string
	SHA256        string
	List          []*Route
	byID          map[string]*Route
	redactHeaders map[string]bool
	redactQuery   map[string]bool
	redactPaths   [][]string
}

func (rs *Routes) Has(id string) bool {
	_, ok := rs.byID[id]
	return ok
}

func (rs *Routes) ids() string {
	ids := make([]string, len(rs.List))
	for i, r := range rs.List {
		ids[i] = r.ID
	}
	return strings.Join(ids, ", ")
}

func Load(path string) (*Routes, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return nil, fmt.Errorf("%s is a symbolic link; name the route file itself", path)
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("%s is not a regular file", path)
	}
	if info.Size() > MaxRouteFile {
		return nil, fmt.Errorf("%s is larger than %d bytes", path, MaxRouteFile)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	rs, err := Parse(data)
	if err != nil {
		return nil, err
	}
	rs.File = path
	return rs, nil
}

func Parse(data []byte) (*Routes, error) {
	sum := sha256.Sum256(data)
	doc, err := parseStrict(data)
	if err != nil {
		return nil, err
	}
	top := doc.Content[0]
	v, err := nodeJSON(top)
	if err != nil {
		return nil, err
	}
	rs, serr := build(v)
	if serr != nil {
		serr.Line = lineOf(top, serr.At)
		return nil, serr
	}
	rs.SHA256 = hex.EncodeToString(sum[:])
	return rs, nil
}

func build(v any) (*Routes, *SpecError) {
	top, err := object(v, nil, "the route file", "version", "redact", "routes")
	if err != nil {
		return nil, err
	}
	if n, ok := top["version"].(json.Number); !ok || n.String() != "1" {
		return nil, errAt(Path{"version"}, "version must be 1")
	}
	rs := &Routes{byID: map[string]*Route{}, redactHeaders: map[string]bool{}, redactQuery: map[string]bool{}}
	for _, h := range builtinRedacted {
		rs.redactHeaders[h] = true
	}
	if rv, ok := top["redact"]; ok {
		if err := rs.buildRedact(rv); err != nil {
			return nil, err
		}
	}
	rl, ok := top["routes"]
	if !ok {
		return nil, errAt(nil, "routes must list at least one route")
	}
	items, err := list(rl, Path{"routes"}, "routes", MaxRoutes)
	if err != nil {
		return nil, err
	}
	if len(items) == 0 {
		return nil, errAt(Path{"routes"}, "routes must list at least one route")
	}
	keys := map[string]string{}
	for i, item := range items {
		at := Path{"routes", i}
		r, key, err := buildRoute(item, at)
		if err != nil {
			return nil, err
		}
		if rs.Has(r.ID) {
			return nil, errAt(at.Key("id"), "route id %q is used twice", r.ID)
		}
		if first, dup := keys[key]; dup {
			return nil, errAt(at.Key("match"), "route %s has the same match as route %s, which comes first and always wins; change one of them or remove one", r.ID, first)
		}
		keys[key] = r.ID
		rs.List = append(rs.List, r)
		rs.byID[r.ID] = r
	}
	return rs, nil
}

func (rs *Routes) buildRedact(v any) *SpecError {
	at := Path{"redact"}
	m, err := object(v, at, "redact", "headers", "query", "json_paths")
	if err != nil {
		return err
	}
	names := func(key string) ([]string, *SpecError) {
		raw, ok := m[key]
		if !ok {
			return nil, nil
		}
		l, err := list(raw, at.Key(key), "redact."+key, 1000)
		if err != nil {
			return nil, err
		}
		out := make([]string, 0, len(l))
		for i, e := range l {
			s, err := text(e, at.Key(key).Index(i), "a name")
			if err != nil {
				return nil, err
			}
			if s == "" {
				return nil, errAt(at.Key(key).Index(i), "a name must not be empty")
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
		if !headerNameRE.MatchString(h) {
			return errAt(at.Key("headers").Index(i), "%q is not a header name", h)
		}
		rs.redactHeaders[strings.ToLower(h)] = true
	}
	qs, err := names("query")
	if err != nil {
		return err
	}
	for _, q := range qs {
		rs.redactQuery[q] = true
	}
	ps, err := names("json_paths")
	if err != nil {
		return err
	}
	for i, p := range ps {
		parts := strings.Split(p, ".")
		for _, s := range parts {
			if s == "" {
				return errAt(at.Key("json_paths").Index(i), "%q must be names joined by dots, such as auth.token", p)
			}
		}
		rs.redactPaths = append(rs.redactPaths, parts)
	}
	return nil
}

func buildRoute(v any, at Path) (*Route, string, *SpecError) {
	m, err := object(v, at, "a route", append([]string{"id", "match"}, BehaviourKeys...)...)
	if err != nil {
		return nil, "", err
	}
	id, ok := m["id"].(string)
	if !ok || !idRE.MatchString(id) {
		return nil, "", errAt(at.Key("id"), "a route needs an id matching ^[a-z][a-z0-9_]{0,62}$")
	}
	r := &Route{ID: id}
	mv, ok := m["match"]
	if !ok {
		return nil, "", errAt(at, "route %s needs match, with path", id)
	}
	mm, err := object(mv, at.Key("match"), "match", "path", "query", "headers")
	if err != nil {
		return nil, "", err
	}
	p, ok := mm["path"].(string)
	if !ok {
		return nil, "", errAt(at.Key("match"), "route %s: match.path is required", id)
	}
	if err := r.buildPath(p, at.Key("match").Key("path")); err != nil {
		return nil, "", err
	}
	if q, ok := mm["query"]; ok {
		vms, err := valueMatches(q, at.Key("match").Key("query"), false)
		if err != nil {
			return nil, "", err
		}
		r.query = vms
	}
	if h, ok := mm["headers"]; ok {
		vms, err := valueMatches(h, at.Key("match").Key("headers"), true)
		if err != nil {
			return nil, "", err
		}
		r.headers = vms
	}
	b, err := ParseBehaviour(m, at)
	if err != nil {
		return nil, "", err
	}
	r.Behaviour = b
	return r, r.matchKey(), nil
}

func (r *Route) buildPath(p string, at Path) *SpecError {
	switch {
	case !strings.HasPrefix(p, "/"):
		return errAt(at, "path %q must start with /", p)
	case strings.ContainsAny(p, "?#"):
		return errAt(at, "path %q can't hold ? or #; match the query with query", p)
	}
	for _, c := range p {
		if c <= ' ' || c == 0x7f {
			return errAt(at, "path %q holds a space or a control character; escape it", p)
		}
	}
	seen := map[string]bool{}
	for i, raw := range strings.Split(p[1:], "/") {
		if strings.ContainsAny(raw, "{}") {
			g := paramRE.FindStringSubmatch(raw)
			if g == nil {
				return errAt(at, "path segment %q: a parameter is a whole segment written {name}", raw)
			}
			if seen[g[1]] {
				return errAt(at, "path names {%s} twice", g[1])
			}
			seen[g[1]] = true
			r.segs = append(r.segs, segment{param: true})
			continue
		}
		lit, err := url.PathUnescape(raw)
		if err != nil {
			return errAt(at, "path segment %q is not a valid escaped segment: %v", raw, err)
		}
		if i == 0 && lit == ControlRoot {
			return errAt(at, "path %q is under /%s/, which the sim keeps for its control API", p, ControlRoot)
		}
		r.segs = append(r.segs, segment{lit: lit})
	}
	r.Path = p
	return nil
}

func valueMatches(v any, at Path, header bool) ([]ValueMatch, *SpecError) {
	m, ok := v.(map[string]any)
	if !ok {
		return nil, errAt(at, "must be a mapping of names to values")
	}
	var out []ValueMatch
	seen := map[string]bool{}
	for _, name := range sortedKeys(m) {
		nat := at.Key(name)
		if name == "" {
			return nil, errAt(at, "a name must not be empty")
		}
		key := name
		if header {
			if !headerNameRE.MatchString(name) {
				return nil, errAt(nat, "%q is not a header name", name)
			}
			key = strings.ToLower(name)
			if seen[key] {
				return nil, errAt(nat, "names %s twice (header names ignore case)", key)
			}
			seen[key] = true
		}
		vm, err := parseValueMatch(m[name], nat, "a value")
		if err != nil {
			return nil, err
		}
		vm.Name = key
		out = append(out, vm)
	}
	return out, nil
}

func (r *Route) matchKey() string {
	segs := make([]string, len(r.segs))
	for i, s := range r.segs {
		if s.param {
			segs[i] = "{}"
		} else {
			segs[i] = "=" + s.lit
		}
	}
	vm := func(l []ValueMatch) []any {
		out := make([]any, len(l))
		for i, v := range l {
			if v.re != nil {
				out[i] = []string{v.Name, "re", v.Src}
			} else {
				out[i] = []string{v.Name, "exact", v.Exact}
			}
		}
		return out
	}
	b, _ := json.Marshal([]any{segs, vm(r.query), vm(r.headers)})
	return string(b)
}

func requestSegments(escaped string) []string {
	raw := strings.Split(strings.TrimPrefix(escaped, "/"), "/")
	out := make([]string, len(raw))
	for i, s := range raw {
		if u, err := url.PathUnescape(s); err == nil {
			out[i] = u
		} else {
			out[i] = s
		}
	}
	return out
}

func (rs *Routes) match(segs []string, query url.Values, header map[string][]string) *Route {
	for _, r := range rs.List {
		if r.matches(segs, query, header) {
			return r
		}
	}
	return nil
}

func (r *Route) matches(segs []string, query url.Values, header map[string][]string) bool {
	if len(segs) != len(r.segs) {
		return false
	}
	for i, s := range r.segs {
		if !s.param && segs[i] != s.lit {
			return false
		}
	}
	for _, q := range r.query {
		if !q.Any(query[q.Name]) {
			return false
		}
	}
	for _, h := range r.headers {
		if !h.Any(header[h.Name]) {
			return false
		}
	}
	return true
}

func parseStrict(data []byte) (*yaml.Node, error) {
	dec := yaml.NewDecoder(bytes.NewReader(data))
	var doc yaml.Node
	if err := dec.Decode(&doc); err != nil {
		if errors.Is(err, io.EOF) {
			return nil, errors.New("empty document")
		}
		return nil, err
	}
	var extra yaml.Node
	switch err := dec.Decode(&extra); {
	case err == nil:
		return nil, fmt.Errorf("line %d: more than one YAML document", extra.Line)
	case !errors.Is(err, io.EOF):
		return nil, err
	}
	if err := checkStrict(&doc); err != nil {
		return nil, err
	}
	if len(doc.Content) == 0 {
		return nil, errors.New("empty document")
	}
	return &doc, nil
}

func checkStrict(n *yaml.Node) error {
	if n.Anchor != "" {
		return fmt.Errorf("line %d: anchor &%s is not allowed; write the repeated part out in full", n.Line, n.Anchor)
	}
	if n.Kind == yaml.AliasNode {
		return fmt.Errorf("line %d: alias is not allowed; write the repeated part out in full", n.Line)
	}
	if n.Style&yaml.TaggedStyle != 0 {
		return fmt.Errorf("line %d: explicit tag %s is not allowed", n.Line, n.Tag)
	}
	if n.Kind == yaml.MappingNode {
		seen := make(map[string]int, len(n.Content)/2)
		for i := 0; i+1 < len(n.Content); i += 2 {
			k := n.Content[i]
			if k.Kind != yaml.ScalarNode {
				return fmt.Errorf("line %d: mapping keys must be scalars", k.Line)
			}
			if k.Tag == "!!merge" {
				return fmt.Errorf("line %d: merge key << is not allowed", k.Line)
			}
			if first, dup := seen[k.Value]; dup {
				return fmt.Errorf("line %d: duplicate key %q (first at line %d)", k.Line, k.Value, first)
			}
			seen[k.Value] = k.Line
		}
	}
	for _, c := range n.Content {
		if err := checkStrict(c); err != nil {
			return err
		}
	}
	return nil
}

func nodeJSON(n *yaml.Node) (any, error) {
	switch n.Kind {
	case yaml.ScalarNode:
		switch n.ShortTag() {
		case "!!null":
			return nil, nil
		case "!!bool":
			var b bool
			if err := n.Decode(&b); err != nil {
				return nil, fmt.Errorf("line %d: %v", n.Line, err)
			}
			return b, nil
		case "!!int":
			var i int64
			if err := n.Decode(&i); err == nil {
				return json.Number(strconv.FormatInt(i, 10)), nil
			}
			var f float64
			if err := n.Decode(&f); err != nil {
				return nil, fmt.Errorf("line %d: %v", n.Line, err)
			}
			return json.Number(strconv.FormatFloat(f, 'g', -1, 64)), nil
		case "!!float":
			var f float64
			if err := n.Decode(&f); err != nil {
				return nil, fmt.Errorf("line %d: %v", n.Line, err)
			}
			if math.IsNaN(f) || math.IsInf(f, 0) {
				return nil, fmt.Errorf("line %d: %s is not a JSON number", n.Line, n.Value)
			}
			return json.Number(strconv.FormatFloat(f, 'g', -1, 64)), nil
		case "!!str":
			return n.Value, nil
		default:
			return nil, fmt.Errorf("line %d: %s values aren't JSON; quote %q to make it text", n.Line, n.ShortTag(), n.Value)
		}
	case yaml.MappingNode:
		out := make(map[string]any, len(n.Content)/2)
		for i := 0; i+1 < len(n.Content); i += 2 {
			v, err := nodeJSON(n.Content[i+1])
			if err != nil {
				return nil, err
			}
			out[n.Content[i].Value] = v
		}
		return out, nil
	case yaml.SequenceNode:
		out := make([]any, 0, len(n.Content))
		for _, c := range n.Content {
			v, err := nodeJSON(c)
			if err != nil {
				return nil, err
			}
			out = append(out, v)
		}
		return out, nil
	}
	return nil, fmt.Errorf("line %d: not a JSON value", n.Line)
}

func lineOf(n *yaml.Node, at Path) int {
	line := n.Line
	for _, s := range at {
		switch x := s.(type) {
		case string:
			if n.Kind != yaml.MappingNode {
				return line
			}
			found := false
			for i := 0; i+1 < len(n.Content); i += 2 {
				if n.Content[i].Value == x {
					line, n, found = n.Content[i].Line, n.Content[i+1], true
					break
				}
			}
			if !found {
				return line
			}
		case int:
			if n.Kind != yaml.SequenceNode || x >= len(n.Content) {
				return line
			}
			n = n.Content[x]
			line = n.Line
		}
	}
	return line
}
