package simhttp

import (
	"net/http"
	"regexp"
	"sort"
	"strings"

	"go.yaml.in/yaml/v3"

	"proctor/simulators/simyaml"
)

const CORSRoute = "(cors)"

var originRE = regexp.MustCompile(`^(https?)://([a-z0-9.-]+|\[[0-9a-f:.]+\])(?::([0-9]{1,5}|\*))?$`)

type corsSpec struct {
	Origins     []string  `yaml:"origins"`
	Credentials yaml.Node `yaml:"credentials"`
	Headers     []string  `yaml:"headers"`
	Expose      []string  `yaml:"expose"`
}

type origin struct {
	scheme, host, port string
}

type cors struct {
	origins     []origin
	credentials bool
	headers     map[string]bool
	expose      []string
}

func defaultPort(scheme string) string {
	if scheme == "https" {
		return "443"
	}
	return "80"
}

func parseOrigin(s string) (origin, bool) {
	g := originRE.FindStringSubmatch(s)
	if g == nil {
		return origin{}, false
	}
	o := origin{scheme: g[1], host: g[2], port: g[3]}
	if o.port == "" {
		o.port = defaultPort(o.scheme)
	}
	return o, true
}

func headerList(list []string, n *yaml.Node, key string) ([]string, error) {
	seen := map[string]bool{}
	var out []string
	for i, h := range list {
		lower := strings.ToLower(h)
		at := simyaml.OrNode(simyaml.Item(simyaml.Child(n, key), i), n)
		switch {
		case !headerNameRE.MatchString(h):
			return nil, simyaml.NodeErrAt(at, "cors.%s: %q is not a header name", key, h)
		case seen[lower]:
			return nil, simyaml.NodeErrAt(at, "cors.%s names %s twice (header names ignore case)", key, h)
		}
		seen[lower] = true
		out = append(out, lower)
	}
	return out, nil
}

func buildCORS(s *corsSpec, n *yaml.Node) (*cors, error) {
	if len(s.Origins) == 0 {
		return nil, simyaml.NodeErrAt(n, "cors.origins must list at least one origin, such as http://127.0.0.1:5173 or http://localhost:* for any port")
	}
	c := &cors{headers: map[string]bool{}}
	if s.Credentials.Kind != 0 {
		if s.Credentials.Kind != yaml.ScalarNode || s.Credentials.ShortTag() != "!!bool" {
			return nil, simyaml.NodeErrAt(&s.Credentials, "cors.credentials must be true or false")
		}
		if err := s.Credentials.Decode(&c.credentials); err != nil {
			return nil, simyaml.NodeErrAt(&s.Credentials, "cors.credentials must be true or false")
		}
	}
	seen := map[string]bool{}
	for i, o := range s.Origins {
		at := simyaml.OrNode(simyaml.Item(simyaml.Child(n, "origins"), i), n)
		p, ok := parseOrigin(o)
		if !ok {
			return nil, simyaml.NodeErrAt(at, "cors.origins: %q must be an origin in lower case, scheme://host with an optional :port or :* for any port, and no path, such as http://127.0.0.1:5173", o)
		}
		if seen[p.scheme+"://"+p.host+":"+p.port] {
			return nil, simyaml.NodeErrAt(at, "cors.origins lists %s twice", o)
		}
		seen[p.scheme+"://"+p.host+":"+p.port] = true
		c.origins = append(c.origins, p)
	}
	hs, err := headerList(s.Headers, n, "headers")
	if err != nil {
		return nil, err
	}
	for _, h := range hs {
		c.headers[h] = true
	}
	if c.expose, err = headerList(s.Expose, n, "expose"); err != nil {
		return nil, err
	}
	return c, nil
}

func (c *cors) allows(o string) bool {
	in, ok := parseOrigin(strings.ToLower(o))
	if !ok || in.port == "*" {
		return false
	}
	for _, p := range c.origins {
		if p.scheme == in.scheme && p.host == in.host && (p.port == "*" || p.port == in.port) {
			return true
		}
	}
	return false
}

func isPreflight(r *http.Request) bool {
	return r.Method == http.MethodOptions && r.Header.Get("Origin") != "" && r.Header.Get("Access-Control-Request-Method") != ""
}

func (rs *Routes) base(hdr http.Header, r *http.Request) {
	for _, h := range rs.shared {
		hdr.Set(h[0], h[1])
	}
	c := rs.cors
	if c == nil {
		return
	}
	hdr.Add("Vary", "Origin")
	o := r.Header.Get("Origin")
	if o == "" || !c.allows(o) {
		return
	}
	hdr.Set("Access-Control-Allow-Origin", o)
	if c.credentials {
		hdr.Set("Access-Control-Allow-Credentials", "true")
	}
	if len(c.expose) > 0 {
		hdr.Set("Access-Control-Expose-Headers", strings.Join(c.expose, ", "))
	}
}

func (rs *Routes) preflight(hdr http.Header, r *http.Request, segs []string) (int, *refusal) {
	hdr.Add("Vary", "Access-Control-Request-Method")
	hdr.Add("Vary", "Access-Control-Request-Headers")
	hdr.Del("Access-Control-Expose-Headers")
	why := rs.preflightRefusal(hdr, r, segs)
	if why != nil {
		hdr.Del("Access-Control-Allow-Origin")
		hdr.Del("Access-Control-Allow-Credentials")
		return http.StatusForbidden, why
	}
	return http.StatusNoContent, nil
}

func (rs *Routes) preflightRefusal(hdr http.Header, r *http.Request, segs []string) *refusal {
	c := rs.cors
	o := r.Header.Get("Origin")
	if !c.allows(o) {
		return refuse("", "origin %s isn't in cors.origins", rs.quoted("origin", o))
	}
	method := r.Header.Get("Access-Control-Request-Method")
	if !rs.hasPath(method, HostName(r.Host), segs) {
		return refuse("", "no route answers %s %s", rs.quoted("access-control-request-method", method), r.URL.EscapedPath())
	}
	var asked []string
	for h := range strings.SplitSeq(r.Header.Get("Access-Control-Request-Headers"), ",") {
		h = strings.ToLower(strings.TrimSpace(h))
		if h == "" {
			continue
		}
		if !c.headers[h] {
			return refuse("", "request header %s isn't in cors.headers", rs.quoted("access-control-request-headers", h))
		}
		asked = append(asked, h)
	}
	sort.Strings(asked)
	hdr.Set("Access-Control-Allow-Methods", method)
	if len(asked) > 0 {
		hdr.Set("Access-Control-Allow-Headers", strings.Join(asked, ", "))
	}
	return nil
}

func (rs *Routes) quoted(header, value string) any {
	if rs.redactHeaders[header] {
		return sent{value}
	}
	return value
}

func (rs *Routes) hasPath(method, host string, segs []string) bool {
	for _, r := range rs.List {
		if r.Method != method || len(r.segs) != len(segs) || r.host != nil && !r.host.any([]string{host}) {
			continue
		}
		same := true
		for i, s := range r.segs {
			if s.param == "" && s.lit != segs[i] {
				same = false
				break
			}
		}
		if same {
			return true
		}
	}
	return false
}
