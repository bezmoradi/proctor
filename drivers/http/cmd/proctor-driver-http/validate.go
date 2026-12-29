package main

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/bezmoradi/proctor/protocol"
	"github.com/bezmoradi/proctor/protocol/control"
	"github.com/bezmoradi/proctor/protocol/jsonpath"
	"github.com/bezmoradi/proctor/protocol/pattern"
	"github.com/bezmoradi/proctor/protocol/refs"
)

const (
	statusPath   = "$.status"
	durationPath = "$.duration_ms"
	timingArg    = "timing"
)

type expectation struct {
	Equal     map[string]any      `json:"equal"`
	Present   []string            `json:"present"`
	Absent    []string            `json:"absent"`
	Keys      map[string][]string `json:"keys"`
	Length    map[string]any      `json:"length"`
	Unordered map[string][]any    `json:"unordered"`
	Any       map[string]any      `json:"any"`
	None      map[string]any      `json:"none"`
	Contains  map[string]any      `json:"contains"`
	Count     map[string]any      `json:"count"`
	Matches   map[string]any      `json:"matches"`
	Excludes  map[string]any      `json:"excludes"`
	Differs   map[string]any      `json:"differs"`
	AtLeast   map[string]any      `json:"at_least"`
	AtMost    map[string]any      `json:"at_most"`
}

func (e expectation) paths() []string {
	var out []string
	out = append(out, slices.Sorted(maps.Keys(e.Equal))...)
	out = append(out, e.Present...)
	out = append(out, e.Absent...)
	out = append(out, slices.Sorted(maps.Keys(e.Keys))...)
	out = append(out, slices.Sorted(maps.Keys(e.Length))...)
	out = append(out, slices.Sorted(maps.Keys(e.Unordered))...)
	out = append(out, slices.Sorted(maps.Keys(e.Any))...)
	out = append(out, slices.Sorted(maps.Keys(e.None))...)
	out = append(out, slices.Sorted(maps.Keys(e.Contains))...)
	out = append(out, slices.Sorted(maps.Keys(e.Count))...)
	out = append(out, slices.Sorted(maps.Keys(e.Matches))...)
	out = append(out, slices.Sorted(maps.Keys(e.Excludes))...)
	out = append(out, slices.Sorted(maps.Keys(e.Differs))...)
	out = append(out, slices.Sorted(maps.Keys(e.AtLeast))...)
	out = append(out, slices.Sorted(maps.Keys(e.AtMost))...)
	return out
}

type validation struct {
	d *driver
	r protocol.ValidateResult
}

func (v *validation) add(rule, path, format string, args ...any) {
	v.r.Problems = append(v.r.Problems, protocol.Problem{Rule: rule, Message: fmt.Sprintf(format, args...), Path: path})
}

func (d *driver) Validate(ctx context.Context, p protocol.ValidateParams) (protocol.ValidateResult, error) {
	v := &validation{d: d, r: protocol.ValidateResult{Kind: protocol.KindAct, Problems: []protocol.Problem{}, Refs: []string{}}}
	switch p.Op {
	case opRequest:
	case opOpen:
		return d.validateOpen(p), nil
	case opFrames:
		return d.validateFrames(p), nil
	case opBurst:
		return d.validateBurst(p), nil
	default:
		v.add("EXE-01", "$.do", "the http driver has no operation %q; it has %s, %s, %s and %s", p.Op, opRequest, opBurst, opOpen, opFrames)
		return v.r, nil
	}
	args, isObject := p.Args.(map[string]any)
	if !isObject {
		v.add("EXE-01", "$.with", "with must be an object with method and path")
		args = map[string]any{}
	}
	v.r.Refs = uniqueSorted(refNames(args))

	method, _ := args["method"].(string)
	literalPath, pathIsText := args["path"].(string)
	declared := readRequest{method: method}
	if !refs.Has(literalPath) {
		declared.path = refs.Literal(literalPath)
	}
	matched, readShows, declaredRead := d.policy.matchRead(v, declared, args)
	declaredRead = declaredRead && pathIsText
	declaredDestructive := pathIsText && d.policy.destructive[declared]
	switch {
	case declaredRead:
		v.r.Uses = []string{readEntry(matched)}
	case declaredDestructive:
		v.r.Uses = []string{destructiveEntry(declared)}
	}
	if knownMethod(method) {
		if observes(method) || declaredRead {
			v.r.Kind = protocol.KindObserve
		}
		v.r.Destructive = destructive(method) || declaredDestructive
	} else if args["method"] != nil {
		v.add("EXE-01", "$.with.method", "unsupported method %s; use one of %s", show(args["method"]), strings.Join(methods, ", "))
	}

	host, headers := v.checkRequest(args, method, p.Files, declaredDestructive)

	var ex expectation
	if p.Expect != nil {
		if err := protocol.Decode(p.Expect, &ex); err != nil {
			v.add("EXE-03", "$.expect", "expect can't be read: %v", err)
			ex = expectation{}
		}
	}
	v.checkClaims(ex)
	v.checkTrace(args, headers, ex, p.Save)
	v.checkTiming(args, ex, p.Save)
	v.checkReplayArg(args)
	v.checkStatus(ex, p)
	if method == "HEAD" {
		v.checkHead(ex, p.Save)
	}
	if v.r.Kind == protocol.KindObserve {
		if method == "OPTIONS" || !checksState(ex) {
			no := false
			v.r.StateCheck = &no
		}
		read := ""
		switch {
		case declaredRead:
			v.r.Shows, read = append([]string(nil), readShows...), matched.String()
		case method == showsMethod && pathIsText:
			v.r.Shows, read = append([]string(nil), d.policy.shows[template(hostTarget(host)+literalPath)]...), showsMethod+" "+template(hostTarget(host)+literalPath)
		}
		if len(v.r.Shows) > 0 {
			v.r.ShowsEntries = map[string]string{}
			for _, act := range v.r.Shows {
				v.r.ShowsEntries[act] = showsEntry(read, act)
			}
		}
	}
	v.checkHeaderCase(ex, p.Save)
	v.checkConflicts(ex)
	v.checkUnordered(ex)
	if method == "GET" || declaredRead {
		v.checkWholeLists(ex, refNames([]any{args["path"], args["query"], args[hostArg], args["body"], args["body_text"]}))
	}
	return v.r, nil
}

func (v *validation) checkRequest(args map[string]any, method string, files map[string]protocol.FileInfo, declaredDestructive bool) (string, map[string]any) {
	host := v.checkHost(args)
	if path, ok := args["path"].(string); ok {
		exact, named := path, refNames(path)
		if declaredDestructive {
			exact, named = path+bodyTarget(args)+rawTarget(args, files), refNames([]any{path, args["body"], args["body_text"]})
		}
		if host != "" {
			exact, named = hostTarget(host)+exact, append(named, refNames(host)...)
		}
		v.r.FixedTarget = !runScoped(named)
		v.r.Targets = []string{template(hostTarget(host) + path)}
		v.r.ExactTargets = []string{exact}
		if err := checkRequestPath(path); err != nil {
			v.add("HTTP-05", "$.with.path", "%v", err)
		}
	} else {
		v.add("HTTP-05", "$.with.path", "path must be text starting with /, got %s", show(args["path"]))
	}

	v.object(args, "query")
	headers := v.object(args, "headers")
	v.checkHeaders(headers)
	v.checkHeaderLines(args, headers)
	v.checkChunked(args)

	v.checkBodyForms(args, method, headers, files, v.d.policy.bodyLimit())

	v.onlyInBodyOrHeaders("$.with.method", args["method"])
	v.onlyInBodyOrHeaders("$.with.host", args[hostArg])
	v.onlyInBodyOrHeaders("$.with.path", args["path"])
	v.onlyInBodyOrHeaders("$.with.query", args["query"])
	return host, headers
}

func (v *validation) checkTrace(args, headers map[string]any, ex expectation, save map[string]string) {
	on, _ := args["trace"].(bool)
	if s, isText := args["trace"].(string); isText && refs.Has(s) {
		v.add("EXE-01", "$.with.trace", "trace must be true or false, not a reference")
	}
	if on {
		for _, name := range append(slices.Sorted(maps.Keys(headers)), lineNames(args)...) {
			if strings.EqualFold(name, traceHeader) {
				v.add("EXE-01", "$.with.headers", "header %q can't be set together with trace: true, which sends a fresh traceparent of its own; drop one of them", name)
			}
		}
		return
	}
	for _, p := range ex.paths() {
		if tracePath(p) {
			v.add("EXE-03", "$.expect", "%s is in the fact only when the request sets trace: true; set it, or remove the expectation", p)
		}
	}
	for _, name := range slices.Sorted(maps.Keys(save)) {
		if tracePath(save[name]) {
			v.add("EXE-03", "$.save."+name, "%s is in the fact only when the request sets trace: true; set it, or remove the save", save[name])
		}
	}
}

func tracePath(p string) bool {
	return rootIs(p, traceIDPath)
}

func rootIs(p, root string) bool {
	segs, err := jsonpath.ParseQuery(p)
	return err == nil && len(segs) > 0 && !segs[0].IsIndex && jsonpath.String(segs[:1]) == root
}

func (v *validation) checkTiming(args map[string]any, ex expectation, save map[string]string) {
	if s, isText := args[timingArg].(string); isText && refs.Has(s) {
		v.add("EXE-01", "$.with."+timingArg, "%s must be true or false, not a reference", timingArg)
	}
	if on, _ := args[timingArg].(bool); on {
		return
	}
	for _, p := range ex.paths() {
		if rootIs(p, durationPath) {
			v.add("EXE-03", "$.expect", "%s is in the fact only when the request sets %s: true; set it, or remove the expectation", p, timingArg)
		}
	}
	for _, name := range slices.Sorted(maps.Keys(save)) {
		if rootIs(save[name], durationPath) {
			v.add("EXE-03", "$.save."+name, "%s is in the fact only when the request sets %s: true; set it, or remove the save", save[name], timingArg)
		}
	}
}

func runScoped(names []string) bool {
	for _, n := range names {
		if refs.RunScoped(n) || savedNameRE.MatchString(n) {
			return true
		}
	}
	return false
}

func bodyTarget(args map[string]any) string {
	var x any
	switch {
	case args["body"] != nil:
		x = args["body"]
	case args["body_text"] != nil:
		x = args["body_text"]
	default:
		return ""
	}
	var b strings.Builder
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(x); err != nil {
		return " " + show(x)
	}
	return " " + strings.TrimSuffix(b.String(), "\n")
}

func (v *validation) object(args map[string]any, key string) map[string]any {
	raw, ok := args[key]
	if !ok || raw == nil {
		return nil
	}
	m, ok := raw.(map[string]any)
	if !ok {
		v.add("EXE-01", "$.with."+key, "%s must be an object of names and values, not %s", key, show(raw))
		return nil
	}
	return m
}

func (v *validation) checkHeaders(headers map[string]any) {
	seen := map[string]string{}
	for _, name := range slices.Sorted(maps.Keys(headers)) {
		at := "$.with.headers"
		if rule, why := forbiddenHeader(name); rule != "" {
			v.add(rule, at, "header %q can't be set by a specification: %s", name, why)
			continue
		}
		if !validHeaderName(name) {
			v.add("EXE-01", at, "header name %q is not a valid HTTP header name; use letters, digits and -, such as X-Request-Id", name)
			continue
		}
		lower := strings.ToLower(name)
		if prev, dup := seen[lower]; dup {
			v.add("EXE-01", at, "headers %q and %q name the same header (header names ignore case); keep one of them", prev, name)
		}
		seen[lower] = name
		if s, ok := headers[name].(string); ok && control.InHeader(s) {
			v.add("EXE-01", at, "header %s holds a line break or another control character; write the value on one line, without control characters", name)
		}
	}
}

func hostTarget(host string) string {
	if host == "" {
		return ""
	}
	return "//" + host
}

func (d *driver) hostProblem(v *validation, host string) {
	if refNames(host) != nil {
		return
	}
	if err := validHostName(host); err != nil {
		v.add("HTTP-05", "$.with.host", "%v", err)
		return
	}
	if d.client != nil && !d.allowedHost(host) {
		v.add("HTTP-05", "$.with.host", "host %q matches none of the binding's virtual_hosts for this driver; name a host they match, or add a pattern for it to virtual_hosts in the binding", host)
	}
}

func (v *validation) checkHost(args map[string]any) string {
	raw, has := args[hostArg]
	if !has {
		return ""
	}
	host, isText := raw.(string)
	if !isText || host == "" {
		v.add("HTTP-05", "$.with.host", "host must be a host name as text, such as \"${box}.localhost\", not %s", show(raw))
		return ""
	}
	v.d.hostProblem(v, host)
	return host
}

func (v *validation) onlyInBodyOrHeaders(at string, value any) {
	reported := map[string]bool{}
	for _, n := range refNames(value) {
		if (refs.IsFill(n) || refs.IsSecret(n)) && !reported[n] {
			reported[n] = true
			v.add("HTTP-02", at, "${%s} may be used only in a request body or request headers", n)
		}
	}
}

func (v *validation) checkClaims(ex expectation) {
	for _, m := range []struct {
		name   string
		claims map[string]any
	}{{"any", ex.Any}, {"none", ex.None}, {"count", ex.Count}} {
		for _, k := range slices.Sorted(maps.Keys(m.claims)) {
			switch c := m.claims[k].(type) {
			case map[string]any, nil:
			case []any:
				for i, item := range c {
					if _, isObject := item.(map[string]any); !isObject {
						v.add("EXE-03", "$.expect."+m.name, "%s of %s: claim[%d] must be an object, not %s", m.name, k, i, show(item))
					}
				}
			default:
				v.add("EXE-03", "$.expect."+m.name, "%s of %s must be an object or a list of objects, not %s", m.name, k, show(c))
			}
		}
	}
}

func httpStatus(x any) (int, bool) {
	n, ok := x.(json.Number)
	if !ok {
		return 0, false
	}
	i, err := strconv.Atoi(n.String())
	if err != nil {
		return 0, false
	}
	return i, i >= 100 && i <= 599
}

func (v *validation) checkStatus(ex expectation, p protocol.ValidateParams) {
	raw, has := ex.Equal[statusPath]
	code, valid := httpStatus(raw)
	switch {
	case !has:
		v.add("EXE-03", "$.expect.equal", "every http.request step expects its status: give equal: { %s: <code> }, such as equal: { %s: 200 }", statusPath, statusPath)
	case !valid:
		v.add("EXE-03", "$.expect.equal", "status %s is not an HTTP status; give a whole number from 100 to 599", show(raw))
	}
	if p.Variant != "" {
		switch {
		case p.Setup:
			v.add("AUTH-06", "$.variant", "a credential variant is for negative tests, not setup; send it in the scenario's own steps")
		case !has:
			v.add("AUTH-06", "$.expect.equal", "a request with credential variant %q must expect 401 or 403 in expect.equal[%q]", p.Variant, statusPath)
		case !valid || (code != 401 && code != 403):
			v.add("AUTH-06", "$.expect.equal", "a request with credential variant %q must expect 401 or 403, not %s", p.Variant, show(raw))
		}
	}
	if p.Setup || !valid || code < 200 || code >= 300 {
		return
	}
	if positiveClaims(ex) > 0 || noBody(ex) {
		return
	}
	switch lone := loneBodyAbsence(ex); {
	case lone != "":
		v.add("EXE-03", "$.expect.absent", "absent: [%s] alone doesn't show that the %d response has no body, since a body that isn't JSON is $.body_text and one that is JSON is $.body; list both, absent: [\"$.body\", \"$.body_text\"], or claim what a header holds", lone, code)
	case code == 204:
		v.add("EXE-03", "$.expect", "a verification step expecting %d must also assert that the body is absent, absent: [\"$.body\", \"$.body_text\"], or claim what a header holds", code)
	default:
		v.add("EXE-03", "$.expect", "a verification step expecting %d must also claim what the response holds: equal, contains, keys, length, unordered, any, none, count, at_least, at_most or a matches whose pattern doesn't match every short text, on a body field or a header, or present of a field below $.body or of a header that not every response carries; absent, excludes, differs, present of $.body or $.body_text, and claims on $.status pass for almost any answer, so they don't count", code)
	}
}

var everyResponse = []string{"connection", "content-length", "content-type", "date", "keep-alive", "server", "transfer-encoding"}

var trivialProbes = []string{"x", "7", "-", "{}", "aZ_9", "\u00e9"}

func noBody(ex expectation) bool {
	return slices.Contains(ex.Absent, "$.body") && slices.Contains(ex.Absent, "$.body_text")
}

func answerPath(p string, present bool) bool {
	segs, err := jsonpath.ParseQuery(p)
	if err != nil || len(segs) == 0 || segs[0].IsIndex {
		return false
	}
	switch segs[0].Name {
	case "body", "body_text":
		return !present || len(segs) > 1
	case "headers", "header_lists", "set_cookies":
		if len(segs) == 1 {
			return false
		}
		return !present || segs[0].Name == "set_cookies" || segs[1].IsIndex || !slices.Contains(everyResponse, strings.ToLower(segs[1].Name))
	}
	return false
}

func trivialPattern(x any) bool {
	s, isText := x.(string)
	if !isText || refs.Has(s) {
		return false
	}
	re, err := pattern.Written(s)
	if err != nil {
		return false
	}
	for _, probe := range trivialProbes {
		if !re.MatchString(probe) {
			return false
		}
	}
	return true
}

func positiveClaims(ex expectation) int {
	n := 0
	for _, p := range ex.Present {
		if answerPath(p, true) {
			n++
		}
	}
	for _, m := range []map[string]any{ex.Equal, ex.Length, ex.Any, ex.None, ex.Contains, ex.Count, ex.AtLeast, ex.AtMost} {
		for p := range m {
			if answerPath(p, false) {
				n++
			}
		}
	}
	for p := range ex.Keys {
		if answerPath(p, false) {
			n++
		}
	}
	for p := range ex.Unordered {
		if answerPath(p, false) {
			n++
		}
	}
	for p, x := range ex.Matches {
		if answerPath(p, false) && !trivialPattern(x) {
			n++
		}
	}
	return n
}

func (v *validation) checkWholeLists(ex expectation, inputs []string) {
	if runScoped(inputs) {
		return
	}
	var claims []string
	add := func(matcher, p string) {
		if under(p, "$.body") && !runScoped(refNames(p)) {
			claims = append(claims, matcher+" "+p)
		}
	}
	for _, p := range slices.Sorted(maps.Keys(ex.Length)) {
		add("length", p)
	}
	for _, p := range slices.Sorted(maps.Keys(ex.Equal)) {
		if holdsList(ex.Equal[p]) {
			add("equal", p)
		}
	}
	for _, p := range slices.Sorted(maps.Keys(ex.Unordered)) {
		add("unordered", p)
	}
	for _, p := range slices.Sorted(maps.Keys(ex.Count)) {
		if !runScoped(refNames(countFilters(ex.Count[p]))) {
			add("count", p)
		}
	}
	if len(claims) == 0 {
		return
	}
	v.add("HTTP-09", "$.expect", "%s claims a whole list, but the request's path, query, host and body hold neither ${run.id}, a ${uuid.<label>} nor a saved value, so the list may include records the scenario didn't create (scope the read to what this scenario made, with a path segment or query parameter holding ${run.id}, a ${uuid.<label>} or a value saved when it was made; or, only if the API can't filter, waive HTTP-09 with the reason, which weakens the check)", strings.Join(claims, ", "))
}

func holdsList(x any) bool {
	switch t := x.(type) {
	case []any:
		return true
	case map[string]any:
		for _, k := range slices.Sorted(maps.Keys(t)) {
			if holdsList(t[k]) {
				return true
			}
		}
	}
	return false
}

func countFilters(x any) []any {
	var out []any
	switch t := x.(type) {
	case map[string]any:
		out = append(out, t["where"])
	case []any:
		for _, c := range t {
			if m, isObject := c.(map[string]any); isObject {
				out = append(out, m["where"])
			}
		}
	}
	return out
}

func loneBodyAbsence(ex expectation) string {
	hasBody, hasText := slices.Contains(ex.Absent, "$.body"), slices.Contains(ex.Absent, "$.body_text")
	switch {
	case hasBody && !hasText:
		return "$.body"
	case hasText && !hasBody:
		return "$.body_text"
	}
	return ""
}

func checksState(ex expectation) bool {
	code, valid := httpStatus(ex.Equal[statusPath])
	if !valid {
		return false
	}
	switch code {
	case 404, 409, 410, 412, 423:
		return true
	}
	return code >= 200 && code < 400
}

func under(p, root string) bool {
	return p == root || strings.HasPrefix(p, root+".") || strings.HasPrefix(p, root+"[")
}

func inBody(p string) bool {
	return under(p, "$.body") || under(p, "$.body_text") || under(p, "$.body_invalid")
}

func (v *validation) checkHead(ex expectation, save map[string]string) {
	at := ""
	if slices.ContainsFunc(ex.paths(), inBody) {
		at = "$.expect"
	}
	if at == "" {
		for _, name := range slices.Sorted(maps.Keys(save)) {
			if inBody(save[name]) {
				at = "$.save"
				break
			}
		}
	}
	if at != "" {
		v.add("EXE-03", at, "a HEAD response has no body, so it can only assert status and headers")
	}
}

var headerRoots = []string{"$.headers", "$.header_lists"}

func headerPath(p string) (name, rest string, ok bool) {
	segs, err := jsonpath.ParseQuery(p)
	if err != nil || len(segs) == 0 || segs[0].IsIndex || !slices.Contains(headerRoots, jsonpath.String(segs[:1])) {
		return "", "", false
	}
	switch {
	case len(segs) == 1:
		return "", "", true
	case segs[1].IsIndex:
		return "", jsonpath.String(segs[1:])[1:], true
	}
	return segs[1].Name, jsonpath.String(segs[2:])[1:], true
}

func headerRoot(p string) string {
	for _, root := range headerRoots {
		if under(p, root) {
			return root
		}
	}
	return ""
}

func (v *validation) checkHeaderCase(ex expectation, save map[string]string) {
	seen := map[string]bool{}
	for _, p := range ex.paths() {
		if !seen[p] {
			seen[p] = true
			v.headerCase("$.expect", p)
		}
	}
	for _, name := range slices.Sorted(maps.Keys(save)) {
		v.headerCase("$.save."+name, save[name])
	}
}

func (v *validation) headerCase(at, p string) {
	name, _, ok := headerPath(p)
	if !ok || name == "" || name == strings.ToLower(name) {
		return
	}
	segs, _ := jsonpath.ParseQuery(p)
	segs[1].Name = strings.ToLower(name)
	v.add("HTTP-08", at, "%s names header %q with capital letters; the driver reports header names in lower case, so write %s", p, name, jsonpath.String(segs))
}

func headerKey(p string) (string, bool) {
	name, rest, ok := headerPath(p)
	if ok && name != "" && rest == "" {
		return "header " + strings.ToLower(name), true
	}
	return p, false
}

func byHeader(paths []string) map[string][]string {
	out := map[string][]string{}
	for _, p := range paths {
		if key, ok := headerKey(p); ok {
			out[key] = append(out[key], p)
		}
	}
	return out
}

func elsewhere(paths []string, p string) bool {
	for _, q := range paths {
		if q != p {
			return true
		}
	}
	return false
}

func (v *validation) checkConflicts(ex expectation) {
	equal := byHeader(slices.Sorted(maps.Keys(ex.Equal)))
	present := byHeader(ex.Present)
	absent := byHeader(ex.Absent)
	contained := byHeader(append(append(append(slices.Sorted(maps.Keys(ex.Contains)), slices.Sorted(maps.Keys(ex.Matches))...), slices.Sorted(maps.Keys(ex.Excludes))...), slices.Sorted(maps.Keys(ex.Differs))...))
	for _, k := range ex.Absent {
		key, isHeader := headerKey(k)
		if !isHeader {
			continue
		}
		name, _, _ := headerPath(k)
		switch {
		case elsewhere(equal[key], k), elsewhere(contained[key], k):
			v.add("HTTP-08", "$.expect.absent", "header %s is both expected and absent", name)
		case elsewhere(present[key], k):
			v.add("HTTP-08", "$.expect.absent", "%s is asserted by both present and absent", k)
		}
	}
	for _, k := range ex.Absent {
		if name, rest, ok := headerPath(k); ok && rest == "" && !validHeaderName(name) {
			v.add("HTTP-08", "$.expect.absent", "absent: invalid header name %q", name)
		}
	}
	for _, k := range slices.Sorted(maps.Keys(ex.Keys)) {
		if key, isHeader := headerKey(k); isHeader && elsewhere(absent[key], k) {
			v.add("HTTP-08", "$.expect.keys", "%s is both absent and given keys", k)
		}
	}
	for _, k := range slices.Sorted(maps.Keys(ex.Length)) {
		if key, isHeader := headerKey(k); isHeader && elsewhere(absent[key], k) {
			v.add("HTTP-08", "$.expect.length", "%s is both absent and given a length", k)
		}
	}
}

func (v *validation) checkUnordered(ex expectation) {
	equal := byHeader(slices.Sorted(maps.Keys(ex.Equal)))
	absent := byHeader(ex.Absent)
	at := "$.expect.unordered"
	for _, k := range slices.Sorted(maps.Keys(ex.Unordered)) {
		name, rest, ok := headerPath(k)
		if !ok {
			continue
		}
		if rest != "" || !validHeaderName(name) {
			v.add("HTTP-08", at, "unordered: invalid header name %q (name one header as %s.<name>)", strings.TrimPrefix(strings.TrimPrefix(k, headerRoot(k)), "."), headerRoot(k))
			continue
		}
		key, _ := headerKey(k)
		if len(equal[key]) > 0 {
			v.add("HTTP-08", at, "header %s is in both equal and unordered", name)
		}
		if elsewhere(absent[key], k) {
			v.add("HTTP-08", at, "header %s is both in unordered and absent", name)
		}
		vals := ex.Unordered[k]
		if len(vals) == 0 {
			v.add("HTTP-08", at, "unordered %s needs at least one value", k)
		}
		seen := map[string]bool{}
		for _, raw := range vals {
			s, isText := raw.(string)
			switch {
			case !isText:
				v.add("HTTP-08", at, "unordered %s: value %s must be text", k, show(raw))
			case strings.TrimSpace(s) != s || s == "":
				v.add("HTTP-08", at, "unordered %s: value %q is empty or has spaces around it", k, s)
			case strings.ContainsAny(s, ",\r\n"):
				v.add("HTTP-08", at, "unordered %s: value %q can't contain a comma or line break; list each value separately", k, s)
			case seen[s]:
				v.add("HTTP-08", at, "unordered %s lists %q twice", k, s)
			}
			if isText {
				seen[s] = true
			}
		}
	}
}

func show(x any) string {
	if s, ok := x.(string); ok {
		return strconv.Quote(s)
	}
	if x == nil {
		return "nothing"
	}
	b, err := json.Marshal(x)
	if err != nil {
		return fmt.Sprintf("%v", x)
	}
	return string(b)
}
