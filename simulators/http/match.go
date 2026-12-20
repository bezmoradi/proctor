package simhttp

import (
	"mime"
	"net"
	"net/http"
	"net/url"
	"strings"

	"github.com/bezmoradi/proctor/protocol/fakerec"
)

type incoming struct {
	method  string
	segs    []string
	query   url.Values
	header  http.Header
	host    string
	name    string
	body    any
	hasJSON bool
	form    url.Values
	hasForm bool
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

func (rs *Routes) match(in *incoming, validate func(*Route) *refusal) (*Route, map[string]string, *refusal) {
	for _, r := range rs.List {
		params, ok := r.matchesHead(in)
		if !ok {
			continue
		}
		if r.validate != "" {
			if why := validate(r); why != nil {
				return r, params, why
			}
		}
		ok, why := r.matchesBody(in)
		if why != nil {
			return r, params, why
		}
		if ok {
			return r, params, nil
		}
	}
	return nil, nil, nil
}

func HostName(host string) string {
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	return strings.ToLower(strings.Trim(host, "[]"))
}

func (r *Route) matchesHead(in *incoming) (map[string]string, bool) {
	if in.method != r.Method || len(in.segs) != len(r.segs) {
		return nil, false
	}
	if r.host != nil && !r.host.any([]string{in.name}) {
		return nil, false
	}
	params := map[string]string{}
	for i, s := range r.segs {
		if s.param != "" {
			params[s.param] = in.segs[i]
			continue
		}
		if in.segs[i] != s.lit {
			return nil, false
		}
	}
	for _, q := range r.query {
		if !q.any(in.query[q.name]) {
			return nil, false
		}
	}
	for _, h := range r.headers {
		var values []string
		if h.name == "host" {
			values = []string{in.host}
		} else {
			values = in.header.Values(h.name)
		}
		if !h.any(values) {
			return nil, false
		}
	}
	return params, true
}

func (r *Route) matchesBody(in *incoming) (bool, *refusal) {
	if r.hasBody && (!in.hasJSON || !subset(r.body, in.body)) {
		return false, nil
	}
	if (len(r.bodyPaths) > 0 || r.aiMatch != nil) && !in.hasJSON {
		return false, nil
	}
	for _, bp := range r.bodyPaths {
		if !bp.Holds(in.body) {
			return false, nil
		}
	}
	if r.aiMatch != nil {
		if why := r.aiMatch.unreadable(in.body); why != nil {
			return false, why
		}
		if !r.aiMatch.holds(in.body) {
			return false, nil
		}
	}
	if len(r.form) > 0 && !in.hasForm {
		return false, nil
	}
	for _, f := range r.form {
		if !f.any(in.form[f.name]) {
			return false, nil
		}
	}
	return true, nil
}

func (v valueMatch) any(values []string) bool {
	for _, s := range values {
		if v.re != nil && v.re.MatchString(s) || v.re == nil && s == v.exact {
			return true
		}
	}
	return false
}

func subset(want, got any) bool {
	switch w := want.(type) {
	case map[string]any:
		g, ok := got.(map[string]any)
		if !ok {
			return false
		}
		for k, wv := range w {
			gv, ok := g[k]
			if !ok || !subset(wv, gv) {
				return false
			}
		}
		return true
	default:
		return fakerec.JSONEqual(want, got)
	}
}

const FormType = "application/x-www-form-urlencoded"

func readForm(contentType string, body capture) (url.Values, bool) {
	mt, _, err := mime.ParseMediaType(contentType)
	if err != nil || mt != FormType || body.total > MaxBodyRead {
		return nil, false
	}
	v, err := url.ParseQuery(string(body.raw))
	if err != nil {
		return nil, false
	}
	return v, true
}
