package protdiff

import (
	"errors"
	"fmt"
	"maps"
	"net/url"
	"path"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"

	"go.yaml.in/yaml/v3"

	"github.com/bezmoradi/proctor/protocol/pattern"
	"proctor/internal/gitrepo"
	"proctor/internal/model"
	"proctor/internal/strictyaml"
)

const (
	fakeReceived   = "received"
	simValueKinds  = 3
	shownPlaces    = 3
	answerNone     = "(none)"
	defaultSimCode = 200
)

var (
	simTopKeys     = []string{"version", "redact", "headers", "cors", "intercept", "routes"}
	simRouteKeys   = []string{"id", "match", "validate", "record", "respond"}
	simAIKinds     = []string{"anthropic", "openai", "openai_responses"}
	simMatchKeys   = append([]string{"method", "path", "host", "query", "headers", "body", "body_paths", "form"}, simAIKinds...)
	simRespondKeys = append([]string{"status", "headers", "json", "text", "file", "error", "delay"}, simAIKinds...)
	simValueNames  = [simValueKinds]string{"query", "headers", "form"}
	simRedactKeys  = []string{"headers", "json_paths", "query", "form"}
	simParam       = regexp.MustCompile(`^\{[A-Za-z_][A-Za-z0-9_]*\}$`)
)

type simValue struct {
	exact   string
	pattern string
	isRE    bool
}

func (v simValue) String() string {
	if v.isRE {
		return "matches " + strconv.Quote(v.pattern)
	}
	return strconv.Quote(v.exact)
}

type simSeg struct {
	lit   string
	param bool
}

type simRoute struct {
	id        string
	index     int
	method    string
	path      string
	segs      []simSeg
	host      *simValue
	values    [simValueKinds]map[string]simValue
	body      any
	hasBody   bool
	bodyPaths map[string]simBodyPath
	ai        *simAI
	validate  string
	status    int
	headers   map[string]any
	answer    string
	json      any
	text      string
	file      string
	delay     string
	key       string
	ws        bool
	answers   map[string]any
}

type simFile struct {
	path      string
	routes    []*simRoute
	shared    map[string]any
	cors      any
	intercept []string
	redact    map[string][]string
}

type simLoad struct {
	present bool
	shaped  bool
	kind    string
	file    *simFile
	oidc    *oidcFile
	mail    *mailFile
	grpc    *grpcFile
	mcp     *mcpFile
	entry   gitrepo.Entry
}

func (l simLoad) parsed() bool {
	return l.file != nil || l.oidc != nil || l.mail != nil || l.grpc != nil || l.mcp != nil
}

func compareSimRoutes(repo Source, root string, bt, ht map[string]gitrepo.Entry, protected []string, bs, hs map[string]scenarioVersion, bc, hc *model.Config) ([]Weakening, []ExpectationChange, map[string]bool, error) {
	named := map[string]namedRoutes{
		simKindHTTP: fakeReadRoutes(model.FakeHTTP, "$.route", bs, hs, bc, hc),
		simKindWS:   fakeReadRoutes(model.FakeWS, "$.route", bs, hs, bc, hc),
	}
	apps := collectAppRequests(bs, hs, bc, hc)
	kinds, renames := simBindings(root, bc, hc, bt, ht)
	renamedFrom := map[string]bool{}
	for _, b := range renames {
		renamedFrom[b] = true
	}
	var ws []Weakening
	var es []ExpectationChange
	shaped := map[string]bool{}
	for _, p := range protected {
		if !strings.HasSuffix(p, ".yaml") && !strings.HasSuffix(p, ".yml") && kinds[p] == "" {
			continue
		}
		if renamedFrom[p] {
			shaped[p] = true
			continue
		}
		bp, kind := p, kinds[p]
		if r, ok := renames[p]; ok {
			bp = r
		}
		b, err := loadSimFile(repo, bt, bp, kind)
		if err != nil {
			return nil, nil, nil, err
		}
		h, err := loadSimFile(repo, ht, p, kind)
		if err != nil {
			return nil, nil, nil, err
		}
		if !b.shaped && !h.shaped {
			continue
		}
		shaped[p] = true
		switch {
		case b.present && !h.present && movedAway(b.entry, bt, ht):
		case h.present && !b.present && movedAway(h.entry, ht, bt):
		case b.present && h.present && (!b.parsed() || !h.parsed() || b.kind != h.kind):
			if b.entry.OID != h.entry.OID || b.entry.Mode != h.entry.Mode || b.kind != h.kind {
				ws = append(ws, Weakening{File: p, Kind: "not_analysed",
					Detail: fmt.Sprintf("the %s changed but one side doesn't decode as one, so it wasn't compared; read the file diff", simKindName[orKind(h.kind, b.kind)])})
			}
		case b.mail != nil || h.mail != nil:
			bm, hm := b.mail, h.mail
			if bm == nil {
				bm = &mailFile{path: bp}
			}
			if hm == nil {
				hm = &mailFile{path: p}
			}
			w, e := compareMail(bm, hm)
			if !h.present {
				e = nil
			}
			if !b.present {
				w = nil
			}
			ws = append(ws, w...)
			es = append(es, e...)
		case b.mcp != nil || h.mcp != nil:
			bm, hm := b.mcp, h.mcp
			if bm == nil {
				bm = &mcpFile{path: bp}
			}
			if hm == nil {
				hm = &mcpFile{path: p}
			}
			w, e := compareMCP(bm, hm)
			if !h.present {
				e = nil
			}
			if !b.present {
				w = nil
			}
			ws = append(ws, w...)
			es = append(es, e...)
		case b.grpc != nil || h.grpc != nil:
			w, e := compareGRPCLoads(b, h, bp, p, bt, ht, grpcReadMethods(bs, hs, bc, hc))
			ws = append(ws, w...)
			es = append(es, e...)
		case b.oidc != nil || h.oidc != nil:
			bo, ho := b.oidc, h.oidc
			if bo == nil {
				bo = &oidcFile{path: bp}
			}
			if ho == nil {
				ho = &oidcFile{path: p}
			}
			w, e := compareOIDC(bo, ho)
			if !h.present {
				e = nil
			}
			if !b.present {
				w = nil
			}
			ws = append(ws, w...)
			es = append(es, e...)
		case b.file != nil && h.file != nil:
			w, e := compareSimFile(b.file, h.file, bt, ht, named[h.kind], apps)
			ws = append(ws, w...)
			es = append(es, e...)
		case b.file != nil && !h.present:
			w, _ := compareSimFile(b.file, &simFile{path: p}, bt, ht, named[b.kind], apps)
			ws = append(ws, w...)
		case h.file != nil && !b.present:
			w, e := compareSimFile(&simFile{path: p}, h.file, bt, ht, named[h.kind], apps)
			ws = append(ws, w...)
			es = append(es, e...)
		}
	}
	return ws, es, shaped, nil
}

func orKind(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

func movedAway(e gitrepo.Entry, from, to map[string]gitrepo.Entry) bool {
	for p, o := range to {
		if _, both := from[p]; !both && o.OID == e.OID && o.Mode == e.Mode {
			return true
		}
	}
	return false
}

func loadSimFile(repo Source, tree map[string]gitrepo.Entry, p, kind string) (simLoad, error) {
	e, ok := tree[p]
	if !ok {
		return simLoad{}, nil
	}
	l := simLoad{present: true, entry: e}
	if !e.Regular() {
		l.shaped, l.kind = kind != "", kind
		return l, nil
	}
	data, err := repo.Blob(e.OID)
	if err != nil {
		return l, err
	}
	doc, err := strictyaml.Parse(data)
	if kind == "" && err == nil {
		switch {
		case simShaped(doc):
			kind = simKindHTTP
		case wsShaped(doc):
			kind = simKindWS
		case mailShaped(doc):
			kind = simKindMail
		case oidcShaped(doc):
			kind = simKindOIDC
		case grpcShaped(doc):
			kind = simKindGRPC
		case mcpShaped(doc):
			kind = simKindMCP
		}
	}
	if kind == "" {
		return l, nil
	}
	l.shaped, l.kind = true, kind
	if err != nil {
		return l, nil
	}
	switch {
	case kind == simKindHTTP && simShaped(doc):
		if f, err := parseSimFile(p, doc); err == nil {
			l.file = f
		}
	case kind == simKindWS && wsShaped(doc):
		if f, err := parseWSFile(p, doc); err == nil {
			l.file = f
		}
	case kind == simKindOIDC && oidcShaped(doc):
		if f, err := parseOIDCFile(p, doc); err == nil {
			l.oidc = f
		}
	case kind == simKindMail && mailShaped(doc):
		if f, err := parseMailFile(p, doc); err == nil {
			l.mail = f
		}
	case kind == simKindGRPC && grpcShaped(doc):
		if f, err := parseGRPCFile(p, doc); err == nil {
			l.grpc = f
		}
	case kind == simKindMCP && mcpShaped(doc):
		if f, err := parseMCPFile(p, doc); err == nil {
			l.mcp = f
		}
	}
	return l, nil
}

func nodeKeys(n *yaml.Node) []string {
	var keys []string
	for i := 0; i+1 < len(n.Content); i += 2 {
		keys = append(keys, n.Content[i].Value)
	}
	return keys
}

func nodeChild(n *yaml.Node, key string) *yaml.Node {
	if n == nil || n.Kind != yaml.MappingNode {
		return nil
	}
	for i := 0; i+1 < len(n.Content); i += 2 {
		if n.Content[i].Value == key {
			return n.Content[i+1]
		}
	}
	return nil
}

func simShaped(doc *yaml.Node) bool {
	if doc == nil || len(doc.Content) == 0 || doc.Content[0].Kind != yaml.MappingNode {
		return false
	}
	top := doc.Content[0]
	for _, k := range nodeKeys(top) {
		if !slices.Contains(simTopKeys, k) {
			return false
		}
	}
	routes := nodeChild(top, "routes")
	if nodeChild(top, "version") == nil || routes == nil || routes.Kind != yaml.SequenceNode {
		return false
	}
	if nodeChild(top, "headers") != nil || nodeChild(top, "cors") != nil || nodeChild(top, "intercept") != nil {
		return true
	}
	for _, r := range routes.Content {
		if nodeChild(nodeChild(r, "match"), "method") != nil {
			return true
		}
	}
	return false
}

func checkKeys(n *yaml.Node, what string, allowed []string) error {
	if n.Kind != yaml.MappingNode {
		return fmt.Errorf("%s isn't a mapping", what)
	}
	for _, k := range nodeKeys(n) {
		if !slices.Contains(allowed, k) {
			return fmt.Errorf("%s has unknown key %s", what, k)
		}
	}
	return nil
}

func scalarText(n *yaml.Node) (string, bool) {
	if n == nil || n.Kind != yaml.ScalarNode || n.ShortTag() == "!!null" {
		return "", false
	}
	return n.Value, true
}

func nodeValue(n *yaml.Node) (any, error) {
	if n == nil {
		return nil, nil
	}
	var v any
	if err := n.Decode(&v); err != nil {
		return nil, err
	}
	return v, nil
}

func parseSimFile(p string, doc *yaml.Node) (*simFile, error) {
	top := doc.Content[0]
	if v, _ := scalarText(nodeChild(top, "version")); v != "1" {
		return nil, errors.New("version isn't 1")
	}
	f := &simFile{path: p, redact: map[string][]string{}}
	if n := nodeChild(top, "headers"); n != nil {
		m, err := headerMap(n)
		if err != nil {
			return nil, err
		}
		f.shared = m
	}
	cors, err := nodeValue(nodeChild(top, "cors"))
	if err != nil {
		return nil, err
	}
	f.cors = cors
	if n := nodeChild(top, "intercept"); n != nil {
		list, ok := scalarList(n)
		if !ok {
			return nil, errors.New("intercept isn't a list of host names")
		}
		f.intercept = list
	}
	if n := nodeChild(top, "redact"); n != nil {
		if err := checkKeys(n, "redact", simRedactKeys); err != nil {
			return nil, err
		}
		for _, k := range simRedactKeys {
			c := nodeChild(n, k)
			if c == nil {
				continue
			}
			list, ok := scalarList(c)
			if !ok {
				return nil, fmt.Errorf("redact.%s isn't a list", k)
			}
			if k == "headers" {
				for i := range list {
					list[i] = strings.ToLower(list[i])
				}
			}
			f.redact[k] = list
		}
	}
	routes := nodeChild(top, "routes")
	if len(routes.Content) == 0 {
		return nil, errors.New("no routes")
	}
	ids := map[string]bool{}
	for i, rn := range routes.Content {
		r, err := parseSimRoute(rn, i)
		if err != nil {
			return nil, err
		}
		if ids[r.id] {
			return nil, fmt.Errorf("route id %s twice", r.id)
		}
		ids[r.id] = true
		f.routes = append(f.routes, r)
	}
	return f, nil
}

func scalarList(n *yaml.Node) ([]string, bool) {
	if n.Kind != yaml.SequenceNode {
		return nil, false
	}
	var out []string
	for _, c := range n.Content {
		s, ok := scalarText(c)
		if !ok {
			return nil, false
		}
		out = append(out, s)
	}
	return out, true
}

func headerMap(n *yaml.Node) (map[string]any, error) {
	if n.Kind != yaml.MappingNode {
		return nil, errors.New("headers isn't a mapping")
	}
	m := map[string]any{}
	for i := 0; i+1 < len(n.Content); i += 2 {
		v, ok := scalarText(n.Content[i+1])
		if !ok {
			return nil, errors.New("a header isn't text")
		}
		m[strings.ToLower(n.Content[i].Value)] = v
	}
	return m, nil
}

func parseSimValue(n *yaml.Node) (simValue, error) {
	if s, ok := scalarText(n); ok {
		return simValue{exact: s}, nil
	}
	if n != nil && n.Kind == yaml.MappingNode && len(n.Content) == 2 && n.Content[0].Value == "matches" {
		src, ok := scalarText(n.Content[1])
		if !ok {
			return simValue{}, errors.New("matches isn't text")
		}
		if _, err := pattern.Whole(src); err != nil {
			return simValue{}, err
		}
		return simValue{pattern: src, isRE: true}, nil
	}
	return simValue{}, errors.New("a value is neither text nor { matches: <RE2> }")
}

func parseSimRoute(n *yaml.Node, index int) (*simRoute, error) {
	if err := checkKeys(n, "a route", simRouteKeys); err != nil {
		return nil, err
	}
	r := &simRoute{index: index, status: defaultSimCode}
	id, ok := scalarText(nodeChild(n, "id"))
	if !ok || id == "" {
		return nil, errors.New("a route has no id")
	}
	r.id = id
	m := nodeChild(n, "match")
	if m == nil {
		return nil, fmt.Errorf("route %s has no match", id)
	}
	if err := checkKeys(m, "match", simMatchKeys); err != nil {
		return nil, err
	}
	if r.method, ok = scalarText(nodeChild(m, "method")); !ok {
		return nil, fmt.Errorf("route %s has no method", id)
	}
	if r.path, ok = scalarText(nodeChild(m, "path")); !ok || !strings.HasPrefix(r.path, "/") {
		return nil, fmt.Errorf("route %s has no path", id)
	}
	for raw := range strings.SplitSeq(r.path[1:], "/") {
		if simParam.MatchString(raw) {
			r.segs = append(r.segs, simSeg{param: true})
			continue
		}
		lit, err := url.PathUnescape(raw)
		if err != nil {
			return nil, err
		}
		r.segs = append(r.segs, simSeg{lit: lit})
	}
	if hn := nodeChild(m, "host"); hn != nil {
		v, err := parseSimValue(hn)
		if err != nil {
			return nil, err
		}
		if !v.isRE {
			v.exact = strings.Trim(v.exact, "[]")
		}
		r.host = &v
	}
	for k, name := range simValueNames {
		r.values[k] = map[string]simValue{}
		vn := nodeChild(m, name)
		if vn == nil {
			continue
		}
		if vn.Kind != yaml.MappingNode {
			return nil, fmt.Errorf("route %s: match.%s isn't a mapping", id, name)
		}
		for i := 0; i+1 < len(vn.Content); i += 2 {
			v, err := parseSimValue(vn.Content[i+1])
			if err != nil {
				return nil, err
			}
			key := vn.Content[i].Value
			if name == "headers" {
				key = strings.ToLower(key)
			}
			r.values[k][key] = v
		}
	}
	if bn := nodeChild(m, "body"); bn != nil {
		v, err := nodeValue(bn)
		if err != nil {
			return nil, err
		}
		r.body, r.hasBody = v, true
	}
	if err := r.parseBodyMatches(m); err != nil {
		return nil, err
	}
	if err := r.parseRespond(nodeChild(n, "respond")); err != nil {
		return nil, err
	}
	if vn := nodeChild(n, "validate"); vn != nil {
		if r.validate, ok = scalarText(vn); !ok || r.validate == "" {
			return nil, fmt.Errorf("route %s: validate isn't text", id)
		}
	}
	if rn := nodeChild(n, "record"); rn != nil && rn.Kind != yaml.MappingNode {
		return nil, fmt.Errorf("route %s: record isn't a mapping", id)
	}
	r.key = canonical([]any{r.method, r.segKey(), r.host, r.valueKey(), r.hasBody, r.body, r.bodyPathsKey(), r.ai.key(), r.validate})
	return r, nil
}

func (r *simRoute) segKey() []string {
	out := make([]string, len(r.segs))
	for i, s := range r.segs {
		out[i] = "=" + s.lit
		if s.param {
			out[i] = "{}"
		}
	}
	return out
}

func (r *simRoute) valueKey() [][]string {
	var out [][]string
	for k, name := range simValueNames {
		for _, n := range slices.Sorted(maps.Keys(r.values[k])) {
			v := r.values[k][n]
			out = append(out, []string{name, n, strconv.FormatBool(v.isRE), v.exact, v.pattern})
		}
	}
	return out
}

func (r *simRoute) parseRespond(n *yaml.Node) error {
	if n == nil {
		return nil
	}
	if err := checkKeys(n, "respond", simRespondKeys); err != nil {
		return err
	}
	if s, ok := scalarText(nodeChild(n, "status")); ok {
		code, err := strconv.Atoi(s)
		if err != nil {
			return err
		}
		r.status = code
	}
	if h := nodeChild(n, "headers"); h != nil {
		m, err := headerMap(h)
		if err != nil {
			return err
		}
		r.headers = m
	}
	if j := nodeChild(n, "json"); j != nil {
		v, err := nodeValue(j)
		if err != nil {
			return err
		}
		r.answer, r.json = "json", v
	}
	if t, ok := scalarText(nodeChild(n, "text")); ok {
		r.answer, r.text = "text", t
	}
	if f, ok := scalarText(nodeChild(n, "file")); ok {
		r.answer, r.file = "file", f
	}
	if e, ok := scalarText(nodeChild(n, "error")); ok {
		r.answer, r.text = "error", e
	}
	for _, kind := range simAIKinds {
		if a := nodeChild(n, kind); a != nil {
			v, err := nodeValue(a)
			if err != nil {
				return err
			}
			r.answer, r.json = kind, v
		}
	}
	r.delay, _ = scalarText(nodeChild(n, "delay"))
	return nil
}

func (r *simRoute) what() string {
	if r.ws {
		return "WebSocket " + r.path
	}
	return r.method + " " + r.path
}

func (r *simRoute) matchText() string {
	var conds []string
	if r.host != nil {
		conds = append(conds, "host "+r.host.String())
	}
	for k, name := range simValueNames {
		for _, n := range slices.Sorted(maps.Keys(r.values[k])) {
			conds = append(conds, name+"."+n+" "+r.values[k][n].String())
		}
	}
	if r.hasBody {
		conds = append(conds, "body "+canonical(r.body))
	}
	conds = append(conds, r.bodyMatchTexts()...)
	if r.validate != "" {
		conds = append(conds, "validate "+r.validate)
	}
	text := r.what()
	if len(conds) > 0 {
		text += " with " + strings.Join(conds, ", ")
	}
	return text
}

type namedRoutes struct {
	label  string
	places map[string][]string
}

func fakeReadRoutes(mode, key string, bs, hs map[string]scenarioVersion, bc, hc *model.Config) namedRoutes {
	fakes := map[string]bool{}
	for _, c := range []*model.Config{bc, hc} {
		if c == nil {
			continue
		}
		for name := range c.Drivers {
			if model.FakeMode(c, name) == mode {
				fakes[name] = true
			}
		}
	}
	seen := map[string]map[string]bool{}
	for _, side := range []map[string]scenarioVersion{hs, bs} {
		for _, id := range slices.Sorted(maps.Keys(side)) {
			sc := side[id].typed
			if sc == nil {
				continue
			}
			for _, st := range append(append(append(append([]model.Step(nil), sc.Setup...), sc.Steps...), sc.Cleanup...), sc.Teardown...) {
				driver, op, ok := strings.Cut(st.Do, ".")
				with, isMap := st.With.(map[string]any)
				if !ok || op != fakeReceived || !fakes[driver] || !isMap {
					continue
				}
				where, _ := with["where"].(map[string]any)
				route, isText := where[key].(string)
				if !isText {
					continue
				}
				if seen[route] == nil {
					seen[route] = map[string]bool{}
				}
				seen[route][id+" "+st.ID] = true
			}
		}
	}
	out := namedRoutes{label: model.OfficialFake + "." + fakeReceived, places: map[string][]string{}}
	for route, places := range seen {
		out.places[route] = slices.Sorted(maps.Keys(places))
	}
	return out
}

func (n namedRoutes) note(id string) string {
	places := n.places[id]
	switch {
	case len(places) == 0:
		return ""
	case len(places) > shownPlaces:
		return fmt.Sprintf("; %s reads it in %s and %d more", n.label, strings.Join(places[:shownPlaces], ", "), len(places)-shownPlaces)
	}
	return "; " + n.label + " reads it in " + strings.Join(places, ", ")
}

type simWeakening struct {
	w     Weakening
	named bool
	order int
}

func compareSimFile(b, h *simFile, bt, ht map[string]gitrepo.Entry, named namedRoutes, apps appRequests) ([]Weakening, []ExpectationChange) {
	file := h.path
	if file == "" {
		file = b.path
	}
	var found []simWeakening
	var es []ExpectationChange
	weaken := func(r *simRoute, kind, detail string, changes []string) {
		_, isNamed := named.places[r.id]
		found = append(found, simWeakening{w: Weakening{File: file, Route: r.id, Kind: kind, Detail: detail + named.note(r.id), Changes: changes}, named: isNamed, order: r.index})
	}
	change := func(id, what, from, to string) {
		step := ""
		if id != "" {
			step = "route " + id
		}
		es = append(es, ExpectationChange{Scenario: file, Step: step, What: what, From: from, To: to})
	}
	pairs, headOf := pairSimRoutes(b.routes, h.routes)
	for _, br := range b.routes {
		hr := pairs[br]
		switch {
		case hr == nil && len(h.routes) == 0:
			weaken(br, "sim_route_removed", fmt.Sprintf("the route file was removed with route %s (%s), so a sim that served it no longer answers that request", br.id, br.what()), nil)
			continue
		case hr == nil:
			weaken(br, "sim_route_removed", fmt.Sprintf("route %s (%s) was removed, so a request it answered now gets a later route's answer or 404", br.id, br.what()), nil)
			continue
		}
		if hr.id != br.id {
			change(hr.id, "sim_route_renamed", br.id, hr.id)
		}
		if widened := matchWidened(br, hr); len(widened) > 0 {
			weaken(hr, "sim_route_match_widened", fmt.Sprintf("route %s's match may now accept requests it refused, so a request the application gets wrong may still be answered", hr.id), widened)
		} else if br.key != hr.key {
			change(hr.id, "sim_route_match_narrowed", br.matchText(), hr.matchText())
		}
		if answer := answerChanges(b.path, h.path, br, hr, bt, ht); len(answer) > 0 {
			weaken(hr, "sim_response_changed", fmt.Sprintf("route %s answers differently, so what the application does with its answer is checked against another answer", hr.id), answer)
		}
	}
	for i, x := range h.routes {
		bx := headOf[x]
		if bx == nil || bx.key != x.key || len(answerChanges(b.path, h.path, bx, x, bt, ht)) > 0 {
			if hits := apps.answeredBy(x); hits != "" {
				what := "added"
				if bx != nil {
					what = "changed"
				}
				weaken(x, "sim_route_answers_app", fmt.Sprintf("%s route %s (%s) could answer what a step sends to the application: %s; a sim stands in for a service the application calls, never for the application, so check that nothing points the application's driver at this sim", what, x.id, x.matchText(), hits), nil)
			}
		}
		var shadowed []string
		for _, y := range h.routes[i+1:] {
			by := headOf[y]
			if by == nil || bx != nil && bx.index < by.index {
				continue
			}
			if mayOverlap(x, y) {
				shadowed = append(shadowed, y.id)
			}
		}
		switch {
		case len(shadowed) > 0 && bx == nil:
			weaken(x, "sim_route_match_widened", fmt.Sprintf("added route %s (%s) comes before route %s and may answer requests it answered", x.id, x.matchText(), strings.Join(shadowed, ", ")), nil)
		case len(shadowed) > 0:
			weaken(x, "sim_route_match_widened", fmt.Sprintf("route %s moved before route %s and may answer requests it answered", x.id, strings.Join(shadowed, ", ")), nil)
		case bx == nil:
			change(x.id, "sim_route_added", answerNone, x.matchText())
		}
	}
	sort.SliceStable(found, func(i, j int) bool {
		if found[i].named != found[j].named {
			return found[i].named
		}
		return found[i].order < found[j].order
	})
	var ws []Weakening
	for _, f := range found {
		ws = append(ws, f.w)
	}
	if len(b.routes) == 0 || len(h.routes) == 0 {
		return ws, es
	}
	if shared := jsonPaths("headers", anyMap(b.shared), anyMap(h.shared)); len(shared) > 0 {
		ws = append(ws, Weakening{File: file, Kind: "sim_response_changed", Detail: "the headers every answer carries changed", Changes: shared})
	}
	if canonical(b.cors) != canonical(h.cors) {
		if h.cors == nil {
			change("", "sim_cors_removed", canonical(b.cors), answerNone)
		} else {
			ws = append(ws, Weakening{File: file, Kind: "sim_route_match_widened", Detail: "cors changed, so a cross-origin request or preflight it refused may now be answered", Changes: jsonPaths("cors", b.cors, h.cors)})
		}
	}
	if gained, lost := setDelta(b.intercept, h.intercept); len(gained) > 0 {
		ws = append(ws, Weakening{File: file, Kind: "sim_route_match_widened", Detail: "intercept now answers HTTPS requests for " + strings.Join(gained, ", ") + " through --proxy, which it refused"})
	} else if len(lost) > 0 {
		change("", "sim_intercept_removed", strings.Join(lost, ", "), answerNone)
	}
	var hidden []string
	for _, k := range simRedactKeys {
		gained, lost := setDelta(b.redact[k], h.redact[k])
		for _, g := range gained {
			hidden = append(hidden, "redact."+k+": + "+strconv.Quote(g))
		}
		if len(lost) > 0 {
			change("", "sim_redact_removed", "redact."+k+" "+strings.Join(lost, ", "), answerNone)
		}
	}
	if len(hidden) > 0 {
		ws = append(ws, Weakening{File: file, Kind: "sim_redact_widened", Detail: "the sim now hides more of what the application sends, so a claim on " + named.label + " such as none, excludes or differs may pass only because it sees [redacted]", Changes: hidden})
	}
	return ws, es
}

func anyMap(m map[string]any) any {
	if m == nil {
		return nil
	}
	return m
}

func setDelta(was, now []string) ([]string, []string) {
	var gained, lost []string
	for _, n := range now {
		if !slices.Contains(was, n) {
			gained = append(gained, n)
		}
	}
	for _, w := range was {
		if !slices.Contains(now, w) {
			lost = append(lost, w)
		}
	}
	return gained, lost
}

func pairSimRoutes(base, head []*simRoute) (map[*simRoute]*simRoute, map[*simRoute]*simRoute) {
	pairs := map[*simRoute]*simRoute{}
	headOf := map[*simRoute]*simRoute{}
	byID := map[string]*simRoute{}
	for _, r := range head {
		byID[r.id] = r
	}
	for _, br := range base {
		if hr, ok := byID[br.id]; ok {
			pairs[br], headOf[hr] = hr, br
		}
	}
	for _, br := range base {
		if pairs[br] != nil {
			continue
		}
		for _, hr := range head {
			if headOf[hr] == nil && hr.key == br.key && !hasID(base, hr.id) {
				pairs[br], headOf[hr] = hr, br
				break
			}
		}
	}
	return pairs, headOf
}

func hasID(routes []*simRoute, id string) bool {
	for _, r := range routes {
		if r.id == id {
			return true
		}
	}
	return false
}

func matchWidened(b, h *simRoute) []string {
	var out []string
	if b.method != h.method {
		out = append(out, "method: "+b.method+" -> "+h.method)
	}
	if !pathNarrower(b.segs, h.segs) {
		out = append(out, "path: "+b.path+" -> "+h.path)
	}
	switch {
	case b.host == nil:
	case h.host == nil:
		out = append(out, "host: - "+b.host.String())
	case !valueNarrower(*b.host, *h.host):
		out = append(out, "host: "+b.host.String()+" -> "+h.host.String())
	}
	for k, name := range simValueNames {
		for _, n := range slices.Sorted(maps.Keys(b.values[k])) {
			bv := b.values[k][n]
			hv, kept := h.values[k][n]
			switch {
			case !kept:
				out = append(out, name+"."+n+": - "+bv.String())
			case !valueNarrower(bv, hv):
				out = append(out, name+"."+n+": "+bv.String()+" -> "+hv.String())
			}
		}
	}
	switch {
	case !b.hasBody:
	case !h.hasBody:
		out = append(out, "body: - "+canonical(b.body))
	case !bodyNarrower(b.body, h.body):
		out = append(out, "body: "+canonical(b.body)+" -> "+canonical(h.body))
	}
	if b.validate != "" && h.validate != b.validate {
		out = append(out, "validate: "+b.validate+" -> "+orNoneText(h.validate))
	}
	return append(out, bodyMatchesWidened(b, h)...)
}

func pathNarrower(b, h []simSeg) bool {
	if len(b) != len(h) {
		return false
	}
	for i := range b {
		if !b[i].param && (h[i].param || h[i].lit != b[i].lit) {
			return false
		}
	}
	return true
}

func literalPattern(src string) (string, bool) {
	re, err := regexp.Compile(src)
	if err != nil {
		return "", false
	}
	return re.LiteralPrefix()
}

func valueNarrower(b, h simValue) bool {
	hExact, hIsExact := h.exact, !h.isRE
	if h.isRE {
		hExact, hIsExact = literalPattern(h.pattern)
	}
	switch {
	case !b.isRE:
		return hIsExact && hExact == b.exact
	case h.isRE && h.pattern == b.pattern:
		return true
	case hIsExact:
		re, err := pattern.Whole(b.pattern)
		return err == nil && re.MatchString(hExact)
	}
	return false
}

func bodyNarrower(b, h any) bool {
	bm, bIsMap := b.(map[string]any)
	if !bIsMap {
		return canonical(b) == canonical(h)
	}
	hm, hIsMap := h.(map[string]any)
	if !hIsMap {
		return false
	}
	for k, bv := range bm {
		hv, ok := hm[k]
		if !ok || !bodyNarrower(bv, hv) {
			return false
		}
	}
	return true
}

func mayOverlap(x, y *simRoute) bool {
	if x.method != y.method || len(x.segs) != len(y.segs) {
		return false
	}
	for i := range x.segs {
		if !x.segs[i].param && !y.segs[i].param && x.segs[i].lit != y.segs[i].lit {
			return false
		}
	}
	if x.host != nil && y.host != nil && disjointValues(*x.host, *y.host) {
		return false
	}
	for k := range simValueNames {
		for n, xv := range x.values[k] {
			if yv, both := y.values[k][n]; both && disjointValues(xv, yv) {
				return false
			}
		}
	}
	if bodyMatchesDisjoint(x, y) {
		return false
	}
	return !x.hasBody || !y.hasBody || !bodiesConflict(x.body, y.body)
}

func disjointValues(a, b simValue) bool {
	switch {
	case !a.isRE && !b.isRE:
		return a.exact != b.exact
	case a.isRE && b.isRE:
		return false
	case a.isRE:
		a, b = b, a
	}
	re, err := pattern.Whole(b.pattern)
	return err == nil && !re.MatchString(a.exact)
}

func bodiesConflict(a, b any) bool {
	am, aIsMap := a.(map[string]any)
	bm, bIsMap := b.(map[string]any)
	switch {
	case aIsMap && bIsMap:
		for k, av := range am {
			if bv, both := bm[k]; both && bodiesConflict(av, bv) {
				return true
			}
		}
		return false
	case aIsMap != bIsMap:
		return true
	}
	return canonical(a) != canonical(b)
}

func answerChanges(bFile, hFile string, b, h *simRoute, bt, ht map[string]gitrepo.Entry) []string {
	if b.ws || h.ws {
		return wsAnswerChanges(b, h)
	}
	var out []string
	if b.status != h.status {
		out = append(out, fmt.Sprintf("status: %d -> %d", b.status, h.status))
	}
	out = append(out, jsonPaths("headers", anyMap(b.headers), anyMap(h.headers))...)
	switch {
	case b.answer != h.answer:
		out = append(out, "answer: "+answerText(b)+" -> "+answerText(h))
	case b.answer == "json", b.answer == "anthropic", b.answer == "openai", b.answer == "openai_responses":
		out = append(out, jsonPaths(b.answer, b.json, h.json)...)
	case (b.answer == "text" || b.answer == "error") && b.text != h.text:
		out = append(out, b.answer+": "+strconv.Quote(b.text)+" -> "+strconv.Quote(h.text))
	case b.answer == "file":
		bp, hp := path.Join(path.Dir(bFile), b.file), path.Join(path.Dir(hFile), h.file)
		switch {
		case b.file != h.file:
			out = append(out, "file: "+strconv.Quote(b.file)+" -> "+strconv.Quote(h.file))
		case bt[bp].OID != ht[hp].OID:
			out = append(out, otherBytes(hp))
		}
	}
	if b.delay != h.delay {
		out = append(out, "delay: "+orNoneText(b.delay)+" -> "+orNoneText(h.delay))
	}
	return out
}

func answerText(r *simRoute) string {
	switch r.answer {
	case "json", "anthropic", "openai", "openai_responses":
		return r.answer + " " + canonical(r.json)
	case "text", "error":
		return r.answer + " " + strconv.Quote(r.text)
	case "file":
		return "file " + strconv.Quote(r.file)
	}
	return "no body"
}

func orNoneText(s string) string {
	if s == "" {
		return answerNone
	}
	return s
}
