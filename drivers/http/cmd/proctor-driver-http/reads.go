package main

import (
	"encoding/json"
	"fmt"
	"maps"
	"math/big"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/bezmoradi/proctor/protocol"
	"github.com/bezmoradi/proctor/protocol/refs"
	"github.com/bezmoradi/proctor/protocol/simprobe"
)

const (
	readsRule      = "HTTP-11"
	unusedRule     = "HTTP-12"
	readsKey       = "reads"
	showsKey       = "shows"
	destructiveKey = "destructive"
	actsKey        = "acts"
	maxBodyKey     = "max_body_bytes"
	bodyKey        = "body"
	readMethod     = "POST"
	showsMethod    = "GET"
	anyValue       = "{}"
)

type readRequest struct {
	method string
	path   string
	body   string
}

func (r readRequest) String() string {
	if r.body != "" {
		return r.method + " " + r.path + " " + r.body
	}
	return r.method + " " + r.path
}

type policy struct {
	reads       map[readRequest][]string
	readBodies  map[readRequest]map[string]any
	shows       map[string][]string
	destructive map[readRequest]bool
	maxBody     int64
	simTarget   bool
}

func (p policy) bodyLimit() int64 {
	if p.maxBody > 0 {
		return p.maxBody
	}
	return defaultMaxBody
}

func readEntry(r readRequest) string {
	return "read " + r.String()
}

func destructiveEntry(r readRequest) string {
	return "destructive " + r.String()
}

func showsEntry(read, act string) string {
	return "shows " + read + " -> " + act
}

func sent(r readRequest) string {
	if r.body != "" {
		return "a step, in setup or not, that sends " + r.method + " " + r.path + " with a body holding " + r.body
	}
	return "a step, in setup or not, that sends " + r.String()
}

func showsUse(read, act string) string {
	return fmt.Sprintf("a scenario where a %s read checks an act on %s through this entry: after the act as its state check, or before a destructive act on a fixed target as its guard, stating an expectation, with no refused credential variant and an outcome that reads state", read, act)
}

func (p policy) entries() []protocol.PolicyEntry {
	out := []protocol.PolicyEntry{}
	for r, shown := range p.reads {
		out = append(out, protocol.PolicyEntry{Key: readEntry(r), Rule: unusedRule, Use: sent(r)})
		for _, act := range shown {
			out = append(out, protocol.PolicyEntry{Key: showsEntry(r.String(), act), Rule: unusedRule, Use: showsUse(r.String(), act)})
		}
	}
	for path, acts := range p.shows {
		read := showsMethod + " " + path
		for _, act := range acts {
			out = append(out, protocol.PolicyEntry{Key: showsEntry(read, act), Rule: unusedRule, Use: showsUse(read, act)})
		}
	}
	for r := range p.destructive {
		out = append(out, protocol.PolicyEntry{Key: destructiveEntry(r), Rule: unusedRule, Use: sent(r)})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Key < out[j].Key })
	return out
}

func template(path string) string {
	return refs.Template(path, anyValue)
}

type policyCheck struct {
	msgs    []string
	bodyBad bool
}

func (c *policyCheck) bad(format string, args ...any) {
	c.msgs = append(c.msgs, "policy: "+fmt.Sprintf(format, args...))
}

func parsePolicy(raw any) (policy, error) {
	if raw == nil {
		return policy{}, nil
	}
	c := &policyCheck{}
	pol, isObject := raw.(map[string]any)
	if !isObject {
		c.bad("must be an object with %s, %s, %s, %s or %s, not %s", readsKey, showsKey, destructiveKey, maxBodyKey, simprobe.Key, show(raw))
		return policy{}, c.err()
	}
	for _, k := range slices.Sorted(maps.Keys(pol)) {
		if k != readsKey && k != showsKey && k != destructiveKey && k != maxBodyKey && k != simprobe.Key {
			c.bad("unknown key %q; the http driver's policy has only %s, %s, %s, %s and %s", k, readsKey, showsKey, destructiveKey, maxBodyKey, simprobe.Key)
		}
	}
	simTarget, err := simprobe.Allowed(raw)
	if err != nil {
		c.bad("%s", strings.TrimPrefix(err.Error(), "policy: "))
	}
	_, hasReads := pol[readsKey]
	_, hasShows := pol[showsKey]
	_, hasDestructive := pol[destructiveKey]
	rawMax, hasMax := pol[maxBodyKey]
	if !hasReads && !hasShows && !hasDestructive && !hasMax && !simTarget {
		c.bad("%s, %s, %s, %s or %s is required; leave policy out when no request is declared a read or destructive, no read is declared to show a path, the request body limit is the default and the target isn't a sim", readsKey, showsKey, destructiveKey, maxBodyKey, simprobe.Key)
	}
	out := policy{reads: map[readRequest][]string{}, readBodies: map[readRequest]map[string]any{}, shows: map[string][]string{}, destructive: map[readRequest]bool{}, simTarget: simTarget}
	if hasReads {
		c.reads(pol[readsKey], out.reads, out.readBodies)
	}
	if hasShows {
		c.showsList(pol[showsKey], out.shows)
	}
	if hasDestructive {
		c.destructiveList(pol[destructiveKey], out.destructive, out.reads)
	}
	if hasMax {
		out.maxBody = c.maxBody(rawMax)
	}
	if len(c.msgs) > 0 {
		return policy{}, c.err()
	}
	return out, nil
}

func (c *policyCheck) err() error {
	rules := readsRule
	switch {
	case c.bodyBad && len(c.msgs) == 1:
		rules = bodyRule
	case c.bodyBad:
		rules = readsRule + ", " + bodyRule
	}
	return fmt.Errorf("%s (%s)", strings.Join(c.msgs, "; "), rules)
}

func (c *policyCheck) list(key string, raw any, what string) []any {
	entries, isList := raw.([]any)
	switch {
	case !isList:
		c.bad("%s must be a list of %s entries, not %s", key, what, show(raw))
	case len(entries) == 0:
		c.bad("%s is empty; list at least one entry, or leave %s out", key, key)
	}
	return entries
}

func (c *policyCheck) reads(raw any, out map[readRequest][]string, bodies map[readRequest]map[string]any) {
	first := map[readRequest]int{}
	anyBody := map[readRequest]int{}
	withBody := map[readRequest]int{}
	for i, e := range c.list(readsKey, raw, "{ method, path }") {
		at := fmt.Sprintf("%s[%d]", readsKey, i)
		entry, isObject := e.(map[string]any)
		if !isObject {
			c.bad("%s must be an object with method and path, not %s", at, show(e))
			continue
		}
		for _, k := range slices.Sorted(maps.Keys(entry)) {
			if k != "method" && k != "path" && k != showsKey && k != bodyKey {
				c.bad("%s: unknown key %q; an entry has only method, path, body and shows", at, k)
			}
		}
		method, methodIsText := entry["method"].(string)
		path, pathIsText := entry["path"].(string)
		ok := true
		switch {
		case !methodIsText:
			c.bad("%s: method must be POST, not %s", at, show(entry["method"]))
			ok = false
		case method != readMethod:
			c.bad("%s: method %q: only POST requests can be declared reads; GET, HEAD and OPTIONS already are, and PUT, PATCH and DELETE change state", at, method)
			ok = false
		}
		switch {
		case !pathIsText:
			c.bad("%s: path must be text starting with /, not %s", at, show(entry["path"]))
			ok = false
		default:
			if err := checkRequestPath(path); err != nil {
				c.bad("%s: %v", at, err)
				ok = false
			}
		}
		var shown []string
		if rawShows, has := entry[showsKey]; has {
			var showsOK bool
			shown, showsOK = c.paths(at+"."+showsKey, rawShows, path)
			ok = ok && showsOK
		}
		var body map[string]any
		canon := ""
		if rawBody, has := entry[bodyKey]; has {
			var bodyOK bool
			body, canon, bodyOK = c.readBody(at+"."+bodyKey, rawBody)
			ok = ok && bodyOK
		}
		if !ok {
			continue
		}
		r := readRequest{method: method, path: path, body: canon}
		if j, dup := first[r]; dup {
			c.bad("%s repeats %s[%d] (%s)", at, readsKey, j, r)
			continue
		}
		route := readRequest{method: method, path: path}
		switch j, all := anyBody[route]; {
		case all:
			c.bad("%s: %s[%d] has no body, so it already matches every %s request; give it a body too, or drop %s", at, readsKey, j, route, at)
			continue
		case canon == "":
			if j, has := withBody[route]; has {
				c.bad("%s has no body, so it would match every %s request, and %s[%d] matches only some by body; give it a body too, or drop it", at, route, readsKey, j)
				continue
			}
			anyBody[route] = i
		default:
			if _, has := withBody[route]; !has {
				withBody[route] = i
			}
			bodies[r] = body
		}
		first[r] = i
		out[r] = shown
	}
}

func (c *policyCheck) readBody(at string, raw any) (map[string]any, string, bool) {
	m, isObject := raw.(map[string]any)
	switch {
	case !isObject:
		c.bad("%s must be an object of the body fields that pick the operation, such as { method: tools/list }, not %s", at, show(raw))
		return nil, "", false
	case len(m) == 0:
		c.bad("%s is empty; name at least one field, or leave body out to match every body", at)
		return nil, "", false
	}
	if !c.bodyFields(at, m) {
		return nil, "", false
	}
	var b strings.Builder
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(m); err != nil {
		c.bad("%s can't be written as JSON: %v", at, err)
		return nil, "", false
	}
	return m, strings.TrimSuffix(b.String(), "\n"), true
}

func (c *policyCheck) bodyFields(at string, m map[string]any) bool {
	ok := true
	for _, k := range slices.Sorted(maps.Keys(m)) {
		here := at + "." + k
		if k == "" {
			c.bad("%s: a field name is empty", at)
			ok = false
			continue
		}
		switch x := m[k].(type) {
		case map[string]any:
			if len(x) == 0 {
				c.bad("%s is empty; name a field inside it, or the value itself", here)
				ok = false
				continue
			}
			ok = c.bodyFields(here, x) && ok
		case string, json.Number, bool, nil:
		default:
			c.bad("%s is %s; a body field is matched as text, a number, true, false, null or an object of fields, not a list", here, show(x))
			ok = false
		}
	}
	return ok
}

func (p policy) matchRead(v *validation, declared readRequest, args map[string]any) (readRequest, []string, bool) {
	if declared.path == "" {
		return readRequest{}, nil, false
	}
	var hits []readRequest
	withBody := false
	for _, r := range p.readsOf(declared) {
		if r.body == "" {
			hits = append(hits, r)
			continue
		}
		withBody = true
		if bodyMatches(p.readBodies[r], args[bodyKey]) {
			hits = append(hits, r)
		}
	}
	if withBody && keyHasRef(args[bodyKey]) {
		v.add(readsRule, "$.with.body", "the policy's reads entries for %s match the body by field, and a field name in this body holds a reference, so which fields the request sends isn't known until it is sent; write the body's field names as text", declared)
		return readRequest{}, nil, false
	}
	switch len(hits) {
	case 0:
		return readRequest{}, nil, false
	case 1:
		return hits[0], p.reads[hits[0]], true
	}
	v.add(readsRule, "$.with.body", "the body matches more than one of the policy's reads entries (%s and %s); give the entries bodies that tell their requests apart", hits[0], hits[1])
	return readRequest{}, nil, false
}

func (p policy) readsOf(route readRequest) []readRequest {
	var out []readRequest
	for r := range p.reads {
		if r.method == route.method && r.path == route.path {
			out = append(out, r)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].body < out[j].body })
	return out
}

func bodyMatches(want map[string]any, got any) bool {
	g, isObject := got.(map[string]any)
	if !isObject {
		return false
	}
	for k, w := range want {
		gv, has := g[k]
		if !has {
			return false
		}
		switch wv := w.(type) {
		case map[string]any:
			if !bodyMatches(wv, gv) {
				return false
			}
		default:
			if !sameValue(wv, gv) {
				return false
			}
		}
	}
	return true
}

func sameValue(want, got any) bool {
	switch w := want.(type) {
	case string:
		g, isText := got.(string)
		return isText && !refs.Has(g) && refs.Literal(g) == w
	case json.Number:
		g, isNumber := got.(json.Number)
		if !isNumber {
			return false
		}
		a, okA := new(big.Rat).SetString(w.String())
		b, okB := new(big.Rat).SetString(g.String())
		return okA && okB && a.Cmp(b) == 0
	case bool:
		g, isBool := got.(bool)
		return isBool && g == w
	case nil:
		return got == nil
	}
	return false
}

func keyHasRef(v any) bool {
	switch x := v.(type) {
	case map[string]any:
		for k, e := range x {
			if refs.Has(k) || keyHasRef(e) {
				return true
			}
		}
	case []any:
		if slices.ContainsFunc(x, keyHasRef) {
			return true
		}
	}
	return false
}

func (c *policyCheck) showsList(raw any, out map[string][]string) {
	first := map[string]int{}
	for i, e := range c.list(showsKey, raw, "{ path, acts }") {
		at := fmt.Sprintf("%s[%d]", showsKey, i)
		entry, isObject := e.(map[string]any)
		if !isObject {
			c.bad("%s must be an object with path and acts, not %s", at, show(e))
			continue
		}
		for _, k := range slices.Sorted(maps.Keys(entry)) {
			if k != "path" && k != actsKey && k != hostArg {
				c.bad("%s: unknown key %q; an entry has only path, acts and host", at, k)
			}
		}
		path, pathIsText := entry["path"].(string)
		ok := true
		host := ""
		if raw, has := entry[hostArg]; has {
			h, isText := raw.(string)
			switch {
			case !isText:
				c.bad("%s: host must be a host name as text, with %s where a step's host has a reference, not %s", at, anyValue, show(raw))
				ok = false
			default:
				if err := validHostName(strings.ReplaceAll(h, anyValue, "x")); err != nil {
					c.bad("%s: %v", at, err)
					ok = false
				}
				host = h
			}
		}
		switch {
		case !pathIsText:
			c.bad("%s: path must be text starting with /, not %s", at, show(entry["path"]))
			ok = false
		default:
			if err := checkRequestPath(path); err != nil {
				c.bad("%s: %v", at, err)
				ok = false
			}
		}
		rawActs, has := entry[actsKey]
		if !has {
			c.bad("%s: acts is required: the paths of the requests whose effect a %s of %s shows", at, showsMethod, show(entry["path"]))
			continue
		}
		acts, actsOK := c.paths(at+"."+actsKey, rawActs, path)
		if !ok || !actsOK {
			continue
		}
		key := hostTarget(host) + path
		if j, dup := first[key]; dup {
			c.bad("%s repeats the host and path of %s[%d] (%s)", at, showsKey, j, key)
			continue
		}
		first[key] = i
		out[key] = acts
	}
}

func (c *policyCheck) destructiveList(raw any, out map[readRequest]bool, reads map[readRequest][]string) {
	first := map[readRequest]int{}
	for i, e := range c.list(destructiveKey, raw, "{ method, path }") {
		at := fmt.Sprintf("%s[%d]", destructiveKey, i)
		entry, isObject := e.(map[string]any)
		if !isObject {
			c.bad("%s must be an object with method and path, not %s", at, show(e))
			continue
		}
		for _, k := range slices.Sorted(maps.Keys(entry)) {
			if k != "method" && k != "path" {
				c.bad("%s: unknown key %q; an entry has only method and path", at, k)
			}
		}
		method, methodIsText := entry["method"].(string)
		path, pathIsText := entry["path"].(string)
		ok := true
		switch {
		case !methodIsText:
			c.bad("%s: method must be POST, not %s", at, show(entry["method"]))
			ok = false
		case method != readMethod:
			c.bad("%s: method %q: only POST requests can be declared destructive; PUT, PATCH and DELETE already are, and GET, HEAD and OPTIONS observe", at, method)
			ok = false
		}
		switch {
		case !pathIsText:
			c.bad("%s: path must be text starting with /, not %s", at, show(entry["path"]))
			ok = false
		default:
			if err := checkRequestPath(path); err != nil {
				c.bad("%s: %v", at, err)
				ok = false
			}
		}
		if !ok {
			continue
		}
		r := readRequest{method: method, path: path}
		if j, dup := first[r]; dup {
			c.bad("%s repeats %s[%d] (%s)", at, destructiveKey, j, r)
			continue
		}
		first[r] = i
		if isRead := len(policy{reads: reads}.readsOf(r)) > 0; isRead {
			c.bad("%s: %s is also in %s; a request can't both observe and destroy", at, r, readsKey)
			continue
		}
		out[r] = true
	}
}

func (c *policyCheck) paths(at string, raw any, own string) ([]string, bool) {
	list, isList := raw.([]any)
	switch {
	case !isList:
		c.bad("%s must be a list of paths, not %s", at, show(raw))
		return nil, false
	case len(list) == 0:
		c.bad("%s is empty; list at least one path, or leave it out", at)
		return nil, false
	}
	ok := true
	seen := map[string]bool{}
	var out []string
	for i, e := range list {
		p, isText := e.(string)
		if !isText {
			c.bad("%s[%d] must be a path starting with /, not %s", at, i, show(e))
			ok = false
			continue
		}
		if err := checkRequestPath(p); err != nil {
			c.bad("%s[%d]: %v", at, i, err)
			ok = false
			continue
		}
		switch {
		case p == own:
			c.bad("%s[%d]: %s is the entry's own path, which a read always shows", at, i, p)
			ok = false
		case seen[p]:
			c.bad("%s lists %s twice", at, p)
			ok = false
		}
		seen[p] = true
		out = append(out, p)
	}
	return out, ok
}

func (c *policyCheck) maxBody(raw any) int64 {
	n, isNumber := raw.(json.Number)
	v, err := strconv.ParseInt(n.String(), 10, 64)
	if !isNumber || err != nil || v < 1 || v > maxBodyLimit {
		c.bad("%s must be a whole number of bytes from 1 to %d (1 GiB), not %s; it bounds every request body a step sends", maxBodyKey, maxBodyLimit, show(raw))
		c.bodyBad = true
		return 0
	}
	return v
}
