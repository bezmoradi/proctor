package protdiff

import (
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strings"

	"go.yaml.in/yaml/v3"
)

var (
	wsTopKeys       = []string{"version", "redact", "routes"}
	wsRouteKeys     = []string{"id", "match", "refuse", "subprotocols", "on_open", "on_message", "close"}
	wsMatchKeys     = []string{"path", "query", "headers"}
	wsAnswerKeys    = []string{"refuse", "subprotocols", "on_open", "on_message", "close"}
	wsRedactKeys    = []string{"headers", "query", "json_paths"}
	wsValueNames    = []string{"query", "headers"}
	wsHandshakeVerb = "GET"
)

func wsShaped(doc *yaml.Node) bool {
	if doc == nil || len(doc.Content) == 0 || doc.Content[0].Kind != yaml.MappingNode {
		return false
	}
	top := doc.Content[0]
	for _, k := range nodeKeys(top) {
		if !slices.Contains(wsTopKeys, k) {
			return false
		}
	}
	routes := nodeChild(top, "routes")
	if nodeChild(top, "version") == nil || routes == nil || routes.Kind != yaml.SequenceNode || len(routes.Content) == 0 {
		return false
	}
	for _, r := range routes.Content {
		m := nodeChild(r, "match")
		if m == nil || m.Kind != yaml.MappingNode || nodeChild(m, "path") == nil || nodeChild(m, "method") != nil {
			return false
		}
	}
	return true
}

func parseWSFile(p string, doc *yaml.Node) (*simFile, error) {
	top := doc.Content[0]
	if err := checkKeys(top, "the route file", wsTopKeys); err != nil {
		return nil, err
	}
	if v, _ := scalarText(nodeChild(top, "version")); v != "1" {
		return nil, errors.New("version isn't 1")
	}
	f := &simFile{path: p, redact: map[string][]string{}}
	if n := nodeChild(top, "redact"); n != nil {
		if err := checkKeys(n, "redact", wsRedactKeys); err != nil {
			return nil, err
		}
		for _, k := range wsRedactKeys {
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
	if routes == nil || routes.Kind != yaml.SequenceNode || len(routes.Content) == 0 {
		return nil, errors.New("no routes")
	}
	ids := map[string]bool{}
	for i, rn := range routes.Content {
		r, err := parseWSRoute(rn, i)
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

func parseWSRoute(n *yaml.Node, index int) (*simRoute, error) {
	if err := checkKeys(n, "a route", wsRouteKeys); err != nil {
		return nil, err
	}
	r := &simRoute{index: index, ws: true, method: wsHandshakeVerb, answers: map[string]any{}}
	id, ok := scalarText(nodeChild(n, "id"))
	if !ok || id == "" {
		return nil, errors.New("a route has no id")
	}
	r.id = id
	m := nodeChild(n, "match")
	if m == nil {
		return nil, fmt.Errorf("route %s has no match", id)
	}
	if err := checkKeys(m, "match", wsMatchKeys); err != nil {
		return nil, err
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
	for k, name := range wsValueNames {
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
	r.values[2] = map[string]simValue{}
	for _, k := range wsAnswerKeys {
		v, err := nodeValue(nodeChild(n, k))
		if err != nil {
			return nil, err
		}
		if v != nil {
			r.answers[k] = v
		}
	}
	r.key = canonical([]any{"ws", r.segKey(), r.valueKey()})
	return r, nil
}

func wsAnswerChanges(b, h *simRoute) []string {
	var out []string
	for _, k := range wsAnswerKeys {
		out = append(out, jsonPaths(k, b.answers[k], h.answers[k])...)
	}
	return out
}
