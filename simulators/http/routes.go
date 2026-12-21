package simhttp

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"go.yaml.in/yaml/v3"

	"github.com/bezmoradi/proctor/protocol/duration"
	"github.com/bezmoradi/proctor/protocol/fakerec"
	"proctor/simulators/simyaml"
)

const (
	MaxRouteFile = 8 << 20
	MaxFileBody  = 8 << 20
	MinDelay     = time.Millisecond
	MaxDelay     = 10 * time.Minute
	ControlRoot  = "__proctor"
	MaxIntercept = 100
	TunnelRoute  = "(tunnel)"
)

var Methods = []string{"GET", "HEAD", "OPTIONS", "POST", "PUT", "PATCH", "DELETE"}

var (
	idRE         = regexp.MustCompile(`^[a-z][a-z0-9_]{0,62}$`)
	paramRE      = regexp.MustCompile(`^\{([A-Za-z_][A-Za-z0-9_]*)\}$`)
	headerNameRE = regexp.MustCompile("^[!#$%&'*+\\-.^_`|~0-9A-Za-z]+$")
)

var builtinRedacted = []string{"authorization", "proxy-authorization", "cookie", "set-cookie", "x-auth-token", "x-subject-token", "private-token", "x-api-key"}

var forbiddenResponseHeaders = map[string]bool{"content-length": true, "transfer-encoding": true, "connection": true}

type fileSpec struct {
	Version   int         `yaml:"version"`
	Redact    redactSpec  `yaml:"redact"`
	Headers   yaml.Node   `yaml:"headers"`
	CORS      *corsSpec   `yaml:"cors"`
	Intercept yaml.Node   `yaml:"intercept"`
	Routes    []routeSpec `yaml:"routes"`
}

type redactSpec struct {
	Headers   []string `yaml:"headers"`
	JSONPaths []string `yaml:"json_paths"`
	Query     []string `yaml:"query"`
	Form      []string `yaml:"form"`
}

type routeSpec struct {
	ID       string      `yaml:"id"`
	Match    matchSpec   `yaml:"match"`
	Validate string      `yaml:"validate"`
	Record   yaml.Node   `yaml:"record"`
	Respond  respondSpec `yaml:"respond"`
}

type matchSpec struct {
	Method    string    `yaml:"method"`
	Path      string    `yaml:"path"`
	Host      yaml.Node `yaml:"host"`
	Query     yaml.Node `yaml:"query"`
	Headers   yaml.Node `yaml:"headers"`
	Body      yaml.Node `yaml:"body"`
	BodyPaths yaml.Node `yaml:"body_paths"`
	Form      yaml.Node `yaml:"form"`
	Anthropic yaml.Node `yaml:"anthropic"`
	OpenAI    yaml.Node `yaml:"openai"`
	Responses yaml.Node `yaml:"openai_responses"`
}

type respondSpec struct {
	Status    *int      `yaml:"status"`
	Headers   yaml.Node `yaml:"headers"`
	JSON      yaml.Node `yaml:"json"`
	Text      yaml.Node `yaml:"text"`
	File      string    `yaml:"file"`
	Anthropic yaml.Node `yaml:"anthropic"`
	OpenAI    yaml.Node `yaml:"openai"`
	Responses yaml.Node `yaml:"openai_responses"`
	Error     yaml.Node `yaml:"error"`
	Delay     string    `yaml:"delay"`
}

type segment struct {
	lit   string
	param string
}

type valueMatch struct {
	name  string
	exact string
	re    *regexp.Regexp
	src   string
}

type Route struct {
	ID        string
	Method    string
	Path      string
	segs      []segment
	params    map[string]bool
	host      *valueMatch
	query     []valueMatch
	headers   []valueMatch
	form      []valueMatch
	body      any
	hasBody   bool
	bodyPaths []fakerec.Match
	aiMatch   *aiMatch
	errorKind string
	ai        *aiAnswer
	validate  string
	record    *recordSpec
	status    int
	header    [][2]string
	json      any
	hasJSON   bool
	text      string
	hasText   bool
	file      []byte
	fileName  string
	hasFile   bool
	delay     time.Duration
}

type InterceptHost struct {
	Name string
	Port string
}

func (h InterceptHost) String() string {
	return net.JoinHostPort(h.Name, h.Port)
}

type Routes struct {
	Path          string
	SHA256        string
	Files         map[string]string
	List          []*Route
	Intercept     []InterceptHost
	byID          map[string]*Route
	redactHeaders map[string]bool
	redactPaths   [][]string
	redactQuery   map[string]bool
	redactForm    map[string]bool
	shared        [][2]string
	cors          *cors
}

func (rs *Routes) Has(id string) bool {
	_, ok := rs.byID[id]
	return ok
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
	sum := sha256.Sum256(data)
	doc, err := simyaml.ParseStrict(data)
	if err != nil {
		return nil, err
	}
	var spec fileSpec
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	if err := dec.Decode(&spec); err != nil {
		return nil, &simyaml.LoadError{Msg: simyaml.Explain(err, reflect.TypeOf(&spec))}
	}
	rs := &Routes{Path: path, SHA256: hex.EncodeToString(sum[:]), byID: map[string]*Route{}}
	if err := rs.build(&spec, doc, filepath.Dir(path)); err != nil {
		return nil, err
	}
	rs.Files = map[string]string{}
	for _, r := range rs.List {
		if r.hasFile {
			fs := sha256.Sum256(r.file)
			rs.Files[r.fileName] = hex.EncodeToString(fs[:])
		}
	}
	return rs, nil
}

func (rs *Routes) build(spec *fileSpec, doc *yaml.Node, dir string) error {
	top := doc.Content[0]
	if top.Kind != yaml.MappingNode {
		return simyaml.NodeErrAt(top, "the route file must be a mapping with version and routes")
	}
	if spec.Version != 1 {
		return simyaml.NodeErrAt(simyaml.Child(top, "version"), "version must be 1")
	}
	if err := rs.buildRedact(spec.Redact, simyaml.Child(top, "redact")); err != nil {
		return err
	}
	if n := simyaml.Child(top, "cors"); n != nil && n.Kind != yaml.MappingNode {
		return simyaml.NodeErrAt(n, "cors must be a mapping with origins and optional credentials, headers and expose")
	}
	if spec.CORS != nil {
		c, err := buildCORS(spec.CORS, simyaml.Child(top, "cors"))
		if err != nil {
			return err
		}
		rs.cors = c
	}
	if err := rs.buildShared(&spec.Headers); err != nil {
		return err
	}
	if err := rs.buildIntercept(&spec.Intercept); err != nil {
		return err
	}
	routesNode := simyaml.Child(top, "routes")
	if len(spec.Routes) == 0 {
		return simyaml.NodeErrAt(simyaml.OrNode(routesNode, top), "routes must list at least one route")
	}
	seen := map[string]int{}
	firstID := map[string]string{}
	for i := range spec.Routes {
		n := simyaml.Item(routesNode, i)
		r, key, err := buildRoute(&spec.Routes[i], n, dir)
		if err != nil {
			return err
		}
		if err := rs.checkRecord(r, simyaml.OrNode(simyaml.Child(n, "record"), n)); err != nil {
			return err
		}
		if line, dup := seen[r.ID]; dup {
			return simyaml.NodeErrAt(simyaml.OrNode(simyaml.Child(n, "id"), n), "duplicate route id %q (first at line %d)", r.ID, line)
		}
		seen[r.ID] = n.Line
		if other, dup := firstID[key]; dup {
			return simyaml.NodeErrAt(simyaml.OrNode(simyaml.Child(n, "match"), n), "route %s has the same match as route %s, which comes first and always wins; change one of them or remove one", r.ID, other)
		}
		firstID[key] = r.ID
		rs.List = append(rs.List, r)
		rs.byID[r.ID] = r
	}
	return nil
}

func (rs *Routes) buildRedact(r redactSpec, n *yaml.Node) error {
	rs.redactHeaders = map[string]bool{}
	for _, h := range builtinRedacted {
		rs.redactHeaders[h] = true
	}
	for i, h := range r.Headers {
		if !headerNameRE.MatchString(h) {
			return simyaml.NodeErrAt(simyaml.OrNode(simyaml.Item(simyaml.Child(n, "headers"), i), n), "redact.headers: %q is not a header name", h)
		}
		rs.redactHeaders[strings.ToLower(h)] = true
	}
	for i, p := range r.JSONPaths {
		parts := strings.Split(p, ".")
		if slices.Contains(parts, "") {
			return simyaml.NodeErrAt(simyaml.OrNode(simyaml.Item(simyaml.Child(n, "json_paths"), i), n), "redact.json_paths: %q must be names joined by dots, such as login.credentials.password", p)
		}
		rs.redactPaths = append(rs.redactPaths, parts)
	}
	rs.redactQuery = map[string]bool{}
	for i, q := range r.Query {
		if q == "" {
			return simyaml.NodeErrAt(simyaml.OrNode(simyaml.Item(simyaml.Child(n, "query"), i), n), "redact.query: a name must not be empty")
		}
		rs.redactQuery[q] = true
	}
	rs.redactForm = map[string]bool{}
	for i, f := range r.Form {
		if f == "" {
			return simyaml.NodeErrAt(simyaml.OrNode(simyaml.Item(simyaml.Child(n, "form"), i), n), "redact.form: a name must not be empty")
		}
		rs.redactForm[f] = true
	}
	return nil
}

func (rs *Routes) buildShared(n *yaml.Node) error {
	if n.Kind == 0 {
		return nil
	}
	if n.Kind != yaml.MappingNode {
		return simyaml.NodeErrAt(n, "headers must be a mapping of names to text, added to every answer")
	}
	seen := map[string]bool{}
	for i := 0; i+1 < len(n.Content); i += 2 {
		k, v := n.Content[i], n.Content[i+1]
		lower := strings.ToLower(k.Value)
		switch {
		case !headerNameRE.MatchString(k.Value):
			return simyaml.NodeErrAt(k, "headers: %q is not a header name", k.Value)
		case seen[lower]:
			return simyaml.NodeErrAt(k, "headers names %s twice (header names ignore case)", k.Value)
		case forbiddenResponseHeaders[lower]:
			return simyaml.NodeErrAt(k, "headers can't set %s; the sim sets it", k.Value)
		case lower == "content-type":
			return simyaml.NodeErrAt(k, "headers can't set Content-Type, which each answer sets for its own body; set it in a route's respond.headers")
		case strings.HasPrefix(lower, "access-control-"):
			return simyaml.NodeErrAt(k, "headers can't set %s; answer cross-origin requests with cors", k.Value)
		case v.Kind != yaml.ScalarNode || v.ShortTag() == "!!null":
			return simyaml.NodeErrAt(v, "headers.%s must be text", k.Value)
		case strings.ContainsAny(v.Value, "\r\n"):
			return simyaml.NodeErrAt(v, "headers.%s holds a line break", k.Value)
		case strings.Contains(v.Value, openBraces):
			return simyaml.NodeErrAt(v, "headers.%s: the headers every answer carries take no templates; put a templated header in a route's respond.headers", k.Value)
		}
		seen[lower] = true
		rs.shared = append(rs.shared, [2]string{k.Value, v.Value})
	}
	return nil
}

func (rs *Routes) buildIntercept(n *yaml.Node) error {
	if n.Kind == 0 {
		return nil
	}
	if n.Kind != yaml.SequenceNode || len(n.Content) == 0 {
		return simyaml.NodeErrAt(n, "intercept must list the host names whose HTTPS requests the sim answers through --proxy, such as [api.vendor.example.test]")
	}
	if len(n.Content) > MaxIntercept {
		return simyaml.NodeErrAt(n, "intercept lists %d hosts; at most %d", len(n.Content), MaxIntercept)
	}
	seen := map[string]int{}
	for _, v := range n.Content {
		if v.Kind != yaml.ScalarNode || v.ShortTag() != "!!str" {
			return simyaml.NodeErrAt(v, "intercept: each entry is a host name, or a host name and a port such as api.vendor.example.test:8443")
		}
		name, port := v.Value, "443"
		if h, p, err := net.SplitHostPort(v.Value); err == nil {
			name, port = h, p
			num, err := strconv.Atoi(p)
			if err != nil || num < 1 || num > 65535 || strconv.Itoa(num) != p {
				return simyaml.NodeErrAt(v, "intercept: %q: the port must be a number from 1 to 65535", v.Value)
			}
		}
		if why := checkHostName(name); why != "" {
			return simyaml.NodeErrAt(v, "intercept: %q %s", v.Value, why)
		}
		h := InterceptHost{Name: name, Port: port}
		if line, dup := seen[h.String()]; dup {
			return simyaml.NodeErrAt(v, "intercept lists %s twice (first at line %d)", h, line)
		}
		seen[h.String()] = v.Line
		rs.Intercept = append(rs.Intercept, h)
	}
	return nil
}

func (rs *Routes) Intercepts(hostport string) (InterceptHost, bool) {
	for _, h := range rs.Intercept {
		if strings.EqualFold(hostport, h.String()) {
			return h, true
		}
	}
	return InterceptHost{}, false
}

func checkHostName(s string) string {
	switch {
	case s == "":
		return "names no host"
	case strings.Contains(s, "*"):
		return "is a wildcard; list each host name the client calls"
	case net.ParseIP(strings.Trim(s, "[]")) != nil:
		return "is an IP address; point a client that calls an address at the sim itself"
	case s != strings.ToLower(s):
		return "must be written in lower case"
	case len(s) > 253:
		return "is longer than 253 characters"
	}
	for label := range strings.SplitSeq(s, ".") {
		if label == "" || len(label) > 63 || strings.Trim(label, "abcdefghijklmnopqrstuvwxyz0123456789-") != "" || label[0] == '-' || label[len(label)-1] == '-' {
			return "is not a host name"
		}
	}
	return ""
}

func buildRoute(s *routeSpec, n *yaml.Node, dir string) (*Route, string, error) {
	r := &Route{ID: s.ID, params: map[string]bool{}}
	if !idRE.MatchString(s.ID) {
		return nil, "", simyaml.NodeErrAt(simyaml.OrNode(simyaml.Child(n, "id"), n), "route id %q must match ^[a-z][a-z0-9_]{0,62}$", s.ID)
	}
	m := simyaml.Child(n, "match")
	if m == nil {
		return nil, "", simyaml.NodeErrAt(n, "route %s has no match", s.ID)
	}
	if !slices.Contains(Methods, s.Match.Method) {
		return nil, "", simyaml.NodeErrAt(simyaml.OrNode(simyaml.Child(m, "method"), m), "route %s: method must be one of %s", s.ID, strings.Join(Methods, ", "))
	}
	r.Method = s.Match.Method
	if err := r.buildPath(s.Match.Path, simyaml.OrNode(simyaml.Child(m, "path"), m)); err != nil {
		return nil, "", err
	}
	if err := r.buildHost(&s.Match.Host); err != nil {
		return nil, "", err
	}
	var err error
	if r.query, err = valueMatches(&s.Match.Query, "query", s.ID, false); err != nil {
		return nil, "", err
	}
	if r.headers, err = valueMatches(&s.Match.Headers, "headers", s.ID, true); err != nil {
		return nil, "", err
	}
	if r.form, err = valueMatches(&s.Match.Form, "form", s.ID, false); err != nil {
		return nil, "", err
	}
	if (s.Match.Body.Kind != 0 || s.Match.BodyPaths.Kind != 0 || s.Match.Anthropic.Kind != 0 || s.Match.OpenAI.Kind != 0 || s.Match.Responses.Kind != 0) && s.Match.Form.Kind != 0 {
		return nil, "", simyaml.NodeErrAt(&s.Match.Form, "route %s: match takes form (a form-encoded body) or body, body_paths, anthropic, openai and openai_responses (a JSON body), not both", s.ID)
	}
	if err := r.buildBodyPaths(&s.Match.BodyPaths); err != nil {
		return nil, "", err
	}
	if err := r.buildAIMatch(map[string]*yaml.Node{KindAnthropic: &s.Match.Anthropic, KindOpenAI: &s.Match.OpenAI, KindResponses: &s.Match.Responses}); err != nil {
		return nil, "", err
	}
	if s.Match.Body.Kind != 0 {
		if err := literalBody(&s.Match.Body, s.ID, "match.body"); err != nil {
			return nil, "", err
		}
		v, err := nodeJSON(&s.Match.Body)
		if err != nil {
			return nil, "", err
		}
		r.body, r.hasBody = v, true
	}
	key, err := r.matchKey()
	if err != nil {
		return nil, "", simyaml.NodeErrAt(m, "route %s: %v", s.ID, err)
	}
	if err := r.buildRespond(&s.Respond, simyaml.Child(n, "respond"), n, dir); err != nil {
		return nil, "", err
	}
	if err := r.buildValidate(s.Validate, simyaml.Child(n, "validate")); err != nil {
		return nil, "", err
	}
	if err := r.buildRecord(&s.Record); err != nil {
		return nil, "", err
	}
	return r, key, nil
}

func (r *Route) buildValidate(kind string, n *yaml.Node) error {
	if n == nil {
		return nil
	}
	if !slices.Contains(aiKinds, kind) {
		return simyaml.NodeErrAt(n, "route %s: validate is %s, the API whose requests the route checks, got %q", r.ID, aiKindsText("or"), kind)
	}
	for _, part := range [][2]string{{"match", r.matchKind()}, {"respond", r.answerKind()}} {
		if part[1] != "" && part[1] != kind {
			return simyaml.NodeErrAt(n, "route %s: validate is %s, and the route's %s is %s; give validate: %s, or remove it", r.ID, kind, part[0], part[1], part[1])
		}
	}
	r.validate = kind
	return nil
}

func (r *Route) matchKind() string {
	if r.aiMatch == nil {
		return ""
	}
	return r.aiMatch.kind
}

func (r *Route) answerKind() string {
	if r.ai == nil {
		return r.errorKind
	}
	return r.ai.kind
}

func (r *Route) buildPath(p string, n *yaml.Node) error {
	switch {
	case p == "":
		return simyaml.NodeErrAt(n, "route %s: path is required", r.ID)
	case !strings.HasPrefix(p, "/"):
		return simyaml.NodeErrAt(n, "route %s: path %q must start with /", r.ID, p)
	case strings.ContainsAny(p, "?#"):
		return simyaml.NodeErrAt(n, "route %s: path %q can't hold ? or #; match the query with query", r.ID, p)
	}
	for _, c := range p {
		if c <= ' ' || c == 0x7f {
			return simyaml.NodeErrAt(n, "route %s: path %q holds a space or a control character; escape it", r.ID, p)
		}
	}
	for i, raw := range strings.Split(p[1:], "/") {
		if strings.ContainsAny(raw, "{}") {
			g := paramRE.FindStringSubmatch(raw)
			if g == nil {
				return simyaml.NodeErrAt(n, "route %s: path segment %q: a parameter is a whole segment written {name}", r.ID, raw)
			}
			if r.params[g[1]] {
				return simyaml.NodeErrAt(n, "route %s: path names {%s} twice", r.ID, g[1])
			}
			r.params[g[1]] = true
			r.segs = append(r.segs, segment{param: g[1]})
			continue
		}
		lit, err := url.PathUnescape(raw)
		if err != nil {
			return simyaml.NodeErrAt(n, "route %s: path segment %q is not a valid escaped segment: %v", r.ID, raw, err)
		}
		if i == 0 && lit == ControlRoot {
			return simyaml.NodeErrAt(n, "route %s: path %q is under /%s/, which the sim keeps for its control API", r.ID, p, ControlRoot)
		}
		r.segs = append(r.segs, segment{lit: lit})
	}
	r.Path = p
	return nil
}

func (r *Route) buildHost(n *yaml.Node) error {
	switch n.Kind {
	case 0:
		return nil
	case yaml.ScalarNode:
		if n.ShortTag() != "!!str" {
			break
		}
		if _, port, err := net.SplitHostPort(n.Value); err == nil && port != "" {
			return simyaml.NodeErrAt(n, "route %s: match.host %q holds a port; give the host name alone, since the port isn't matched", r.ID, n.Value)
		}
		why := ""
		switch {
		case strings.Contains(n.Value, "*"):
			why = "is a wildcard; match several hosts with { matches: <RE2> }"
		case net.ParseIP(strings.Trim(n.Value, "[]")) != nil:
			if n.Value != strings.ToLower(n.Value) {
				why = "must be written in lower case"
			}
		default:
			why = checkHostName(n.Value)
		}
		if why != "" {
			return simyaml.NodeErrAt(n, "route %s: match.host %q %s", r.ID, n.Value, why)
		}
		r.host = &valueMatch{name: "host", exact: strings.Trim(n.Value, "[]")}
		return nil
	case yaml.MappingNode:
		if len(n.Content) != 2 || n.Content[0].Value != "matches" || n.Content[1].Kind != yaml.ScalarNode {
			break
		}
		src := n.Content[1].Value
		re, err := regexp.Compile(`^(?:` + src + `)$`)
		if err != nil {
			return simyaml.NodeErrAt(n.Content[1], "route %s: match.host: invalid RE2 pattern: %v", r.ID, err)
		}
		r.host = &valueMatch{name: "host", re: re, src: src}
		return nil
	}
	return simyaml.NodeErrAt(n, "route %s: match.host: give the host name, such as api.vendor.example.test, or { matches: <RE2> }", r.ID)
}

func valueMatches(n *yaml.Node, what, id string, header bool) ([]valueMatch, error) {
	if n.Kind == 0 {
		return nil, nil
	}
	if n.Kind != yaml.MappingNode {
		return nil, simyaml.NodeErrAt(n, "route %s: match.%s must be a mapping of names to values", id, what)
	}
	var out []valueMatch
	seen := map[string]bool{}
	for i := 0; i+1 < len(n.Content); i += 2 {
		k, v := n.Content[i], n.Content[i+1]
		name := k.Value
		if name == "" {
			return nil, simyaml.NodeErrAt(k, "route %s: match.%s: a name must not be empty", id, what)
		}
		if header {
			if !headerNameRE.MatchString(name) {
				return nil, simyaml.NodeErrAt(k, "route %s: match.headers: %q is not a header name", id, name)
			}
			name = strings.ToLower(name)
			if seen[name] {
				return nil, simyaml.NodeErrAt(k, "route %s: match.headers names %s twice (header names ignore case)", id, name)
			}
			seen[name] = true
		}
		vm := valueMatch{name: name}
		switch v.Kind {
		case yaml.ScalarNode:
			if v.ShortTag() == "!!null" {
				return nil, simyaml.NodeErrAt(v, "route %s: match.%s.%s: give the exact text or { matches: <RE2> }", id, what, k.Value)
			}
			vm.exact = v.Value
		case yaml.MappingNode:
			if len(v.Content) != 2 || v.Content[0].Value != "matches" || v.Content[1].Kind != yaml.ScalarNode {
				return nil, simyaml.NodeErrAt(v, "route %s: match.%s.%s: a mapping takes only matches: <RE2 pattern>", id, what, k.Value)
			}
			src := v.Content[1].Value
			re, err := regexp.Compile(`^(?:` + src + `)$`)
			if err != nil {
				return nil, simyaml.NodeErrAt(v.Content[1], "route %s: match.%s.%s: invalid RE2 pattern: %v", id, what, k.Value, err)
			}
			vm.re, vm.src = re, src
		default:
			return nil, simyaml.NodeErrAt(v, "route %s: match.%s.%s: give the exact text or { matches: <RE2> }", id, what, k.Value)
		}
		out = append(out, vm)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].name < out[j].name })
	return out, nil
}

func (r *Route) matchKey() (string, error) {
	segs := make([]string, len(r.segs))
	for i, s := range r.segs {
		if s.param != "" {
			segs[i] = "{}"
		} else {
			segs[i] = "=" + s.lit
		}
	}
	vm := func(list []valueMatch) []any {
		out := make([]any, len(list))
		for i, v := range list {
			if v.re != nil {
				out[i] = []string{v.name, "re", v.src}
			} else {
				out[i] = []string{v.name, "exact", v.exact}
			}
		}
		return out
	}
	var host []any
	if r.host != nil {
		host = vm([]valueMatch{*r.host})
	}
	var ai []any
	if r.aiMatch != nil {
		ai = r.aiMatch.key()
	}
	key := []any{r.Method, segs, host, vm(r.query), vm(r.headers), vm(r.form), r.hasBody, r.body, r.bodyPathsKey(), ai}
	b, err := json.Marshal(key)
	return string(b), err
}

func (r *Route) buildRespond(s *respondSpec, n, routeNode *yaml.Node, dir string) error {
	at := simyaml.OrNode(n, routeNode)
	r.status = 200
	if s.Status != nil {
		if *s.Status < 200 || *s.Status > 599 {
			return simyaml.NodeErrAt(simyaml.OrNode(simyaml.Child(n, "status"), at), "route %s: status must be from 200 to 599", r.ID)
		}
		r.status = *s.Status
	}
	bodies := 0
	ai := s.Anthropic.Kind != 0 || s.OpenAI.Kind != 0 || s.Responses.Kind != 0
	for _, set := range []bool{s.JSON.Kind != 0, s.Text.Kind != 0, s.File != "", s.Anthropic.Kind != 0, s.OpenAI.Kind != 0, s.Responses.Kind != 0, s.Error.Kind != 0} {
		if set {
			bodies++
		}
	}
	if bodies > 1 {
		return simyaml.NodeErrAt(at, "route %s: respond takes at most one of %s", r.ID, answerBodiesText("and", "file"))
	}
	if bodies == 1 && (r.status == 204 || r.status == 304) {
		return simyaml.NodeErrAt(at, "route %s: a %d answer has no body; remove %s", r.ID, r.status, answerBodiesText("or", "file"))
	}
	if ai && r.status != 200 {
		return simyaml.NodeErrAt(simyaml.OrNode(simyaml.Child(n, "status"), at), "route %s: %s", r.ID, errAIStatus)
	}
	if s.Error.Kind != 0 && s.Status != nil {
		return simyaml.NodeErrAt(simyaml.OrNode(simyaml.Child(n, "status"), at), "route %s: %s", r.ID, errErrorStatus)
	}
	contentType := ""
	if s.Headers.Kind != 0 {
		if s.Headers.Kind != yaml.MappingNode {
			return simyaml.NodeErrAt(&s.Headers, "route %s: respond.headers must be a mapping of names to text", r.ID)
		}
		seen := map[string]bool{}
		for i := 0; i+1 < len(s.Headers.Content); i += 2 {
			k, v := s.Headers.Content[i], s.Headers.Content[i+1]
			lower := strings.ToLower(k.Value)
			switch {
			case !headerNameRE.MatchString(k.Value):
				return simyaml.NodeErrAt(k, "route %s: respond.headers: %q is not a header name", r.ID, k.Value)
			case seen[lower]:
				return simyaml.NodeErrAt(k, "route %s: respond.headers names %s twice (header names ignore case)", r.ID, k.Value)
			case forbiddenResponseHeaders[lower]:
				return simyaml.NodeErrAt(k, "route %s: respond.headers can't set %s; the sim sets it", r.ID, k.Value)
			case v.Kind != yaml.ScalarNode || v.ShortTag() == "!!null":
				return simyaml.NodeErrAt(v, "route %s: respond.headers.%s must be text", r.ID, k.Value)
			case strings.ContainsAny(v.Value, "\r\n"):
				return simyaml.NodeErrAt(v, "route %s: respond.headers.%s holds a line break", r.ID, k.Value)
			}
			if err := r.checkTemplates(v.Value, v); err != nil {
				return err
			}
			seen[lower] = true
			if lower == "content-type" {
				contentType = v.Value
				if ai || s.Error.Kind != 0 {
					return simyaml.NodeErrAt(k, "route %s: respond.headers can't set Content-Type for %s", r.ID, errOwnContentType)
				}
			}
			r.header = append(r.header, [2]string{k.Value, v.Value})
		}
	}
	switch {
	case s.JSON.Kind != 0:
		v, err := nodeJSON(&s.JSON)
		if err != nil {
			return err
		}
		if err := r.checkValueTemplates(v, &s.JSON); err != nil {
			return err
		}
		r.json, r.hasJSON = v, true
	case s.Text.Kind != 0:
		if s.Text.Kind != yaml.ScalarNode || s.Text.ShortTag() == "!!null" {
			return simyaml.NodeErrAt(&s.Text, "route %s: respond.text must be text", r.ID)
		}
		if err := r.checkTemplates(s.Text.Value, &s.Text); err != nil {
			return err
		}
		r.text, r.hasText = s.Text.Value, true
	case s.Error.Kind != 0:
		if s.Error.Kind != yaml.ScalarNode || s.Error.ShortTag() != "!!str" {
			return simyaml.NodeErrAt(&s.Error, "route %s: respond.error names an error of the catalog: %s", r.ID, providerErrorNames())
		}
		if err := r.useProviderError(s.Error.Value, r); err != nil {
			return simyaml.NodeErrAt(&s.Error, "route %s: respond.error: %v", r.ID, err)
		}
	case ai:
		kind, node := KindAnthropic, &s.Anthropic
		switch {
		case s.OpenAI.Kind != 0:
			kind, node = KindOpenAI, &s.OpenAI
		case s.Responses.Kind != 0:
			kind, node = KindResponses, &s.Responses
		}
		v, err := nodeJSON(node)
		if err != nil {
			return err
		}
		a, err := buildAIAnswer(kind, v, "respond."+kind)
		if err != nil {
			return simyaml.NodeErrAt(node, "route %s: %v", r.ID, err)
		}
		for _, t := range a.templated() {
			if err := r.checkValueTemplates(t, node); err != nil {
				return err
			}
		}
		r.ai = a
	case s.File != "":
		fn := simyaml.OrNode(simyaml.Child(n, "file"), at)
		if contentType == "" {
			return simyaml.NodeErrAt(fn, "route %s: a file answer needs a Content-Type in respond.headers", r.ID)
		}
		b, err := readBodyFile(dir, s.File)
		if err != nil {
			return simyaml.NodeErrAt(fn, "route %s: file %s: %v", r.ID, s.File, err)
		}
		r.file, r.fileName, r.hasFile = b, s.File, true
	}
	if s.Delay != "" {
		d, err := duration.Parse(s.Delay)
		if err != nil || d < MinDelay || d > MaxDelay {
			return simyaml.NodeErrAt(simyaml.OrNode(simyaml.Child(n, "delay"), at), "route %s: delay %q must be a duration from 1ms to 10m, such as 200ms", r.ID, s.Delay)
		}
		r.delay = d
	}
	return nil
}

func (r *Route) buildAIMatch(nodes map[string]*yaml.Node) error {
	var kind string
	for _, k := range aiKinds {
		if nodes[k].Kind == 0 {
			continue
		}
		if kind != "" {
			return simyaml.NodeErrAt(nodes[k], "route %s: match takes one of %s, not two", r.ID, aiKindsText("and"))
		}
		kind = k
	}
	if kind == "" {
		return nil
	}
	node := nodes[kind]
	v, err := nodeJSON(node)
	if err != nil {
		return err
	}
	m, err := buildAIMatch(kind, v)
	if err != nil {
		return simyaml.NodeErrAt(node, "route %s: %v", r.ID, err)
	}
	r.aiMatch = m
	return nil
}

func readBodyFile(dir, name string) ([]byte, error) {
	if filepath.IsAbs(name) || strings.HasPrefix(name, "/") || strings.Contains(name, `\`) {
		return nil, errors.New("the path must be relative to the route file's folder")
	}
	parts := strings.Split(name, "/")
	for _, p := range parts {
		if p == ".." {
			return nil, errors.New("the path can't hold ..")
		}
		if p == "" || p == "." {
			return nil, errors.New("the path must be in clean form, without empty or . segments")
		}
	}
	at := dir
	for i, p := range parts {
		at = filepath.Join(at, p)
		info, err := os.Lstat(at)
		if err != nil {
			return nil, err
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return nil, fmt.Errorf("%s is a symbolic link", filepath.Join(parts[:i+1]...))
		}
		if i == len(parts)-1 {
			if !info.Mode().IsRegular() {
				return nil, errors.New("not a regular file")
			}
			if info.Size() > MaxFileBody {
				return nil, fmt.Errorf("larger than %d bytes", MaxFileBody)
			}
		}
	}
	b, err := os.ReadFile(at)
	if err != nil {
		return nil, err
	}
	if len(b) > MaxFileBody {
		return nil, fmt.Errorf("larger than %d bytes", MaxFileBody)
	}
	return b, nil
}

func literalBody(n *yaml.Node, id, at string) error {
	switch n.Kind {
	case yaml.MappingNode:
		if len(n.Content) == 2 && n.Content[0].Value == "matches" && n.Content[1].Kind == yaml.ScalarNode {
			return simyaml.NodeErrAt(n, "route %s: %s: { matches: ... } inside an exact JSON value isn't supported: it would only match an object whose one key is matches; give the field its own path in match.body_paths, such as body_paths: { \"$.user.email\": { matches: <RE2> } }", id, at)
		}
		for i := 0; i+1 < len(n.Content); i += 2 {
			if err := literalBody(n.Content[i+1], id, at+"."+n.Content[i].Value); err != nil {
				return err
			}
		}
	case yaml.SequenceNode:
		for i, c := range n.Content {
			if err := literalBody(c, id, fmt.Sprintf("%s[%d]", at, i)); err != nil {
				return err
			}
		}
	}
	return nil
}

func (r *Route) checkValueTemplates(v any, n *yaml.Node) error {
	switch x := v.(type) {
	case string:
		return r.checkTemplates(x, n)
	case map[string]any:
		for _, k := range simyaml.SortedKeys(x) {
			if strings.Contains(k, openBraces) {
				return simyaml.NodeErrAt(n, "route %s: respond.json key %q: templates go only in values", r.ID, k)
			}
			if err := r.checkValueTemplates(x[k], n); err != nil {
				return err
			}
		}
	case []any:
		for _, e := range x {
			if err := r.checkValueTemplates(e, n); err != nil {
				return err
			}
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
				return nil, simyaml.NodeErrAt(n, "%v", err)
			}
			return b, nil
		case "!!int":
			var i int64
			if err := n.Decode(&i); err == nil {
				return json.Number(strconv.FormatInt(i, 10)), nil
			}
			var f float64
			if err := n.Decode(&f); err != nil {
				return nil, simyaml.NodeErrAt(n, "%v", err)
			}
			return json.Number(strconv.FormatFloat(f, 'g', -1, 64)), nil
		case "!!float":
			var f float64
			if err := n.Decode(&f); err != nil {
				return nil, simyaml.NodeErrAt(n, "%v", err)
			}
			if math.IsNaN(f) || math.IsInf(f, 0) {
				return nil, simyaml.NodeErrAt(n, "%s is not a JSON number", n.Value)
			}
			return json.Number(strconv.FormatFloat(f, 'g', -1, 64)), nil
		default:
			return n.Value, nil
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
	return nil, simyaml.NodeErrAt(n, "not a JSON value")
}
