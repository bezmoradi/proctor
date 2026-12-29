package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net/http"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/bezmoradi/proctor/protocol"
	"github.com/bezmoradi/proctor/protocol/jsonpath"
	"github.com/bezmoradi/proctor/protocol/plural"
	"github.com/bezmoradi/proctor/protocol/refs"
)

const (
	copiesArg   = "copies"
	methodArg   = "method"
	pathArg     = "path"
	identityArg = "identity"
	onArg       = "on"
	variantArg  = "variant"
	shownKinds  = 5
	minCopies   = 2
	maxCopies   = 50
	answersPath = "$.answers"
)

var copyKeys = []string{methodArg, pathArg, identityArg, onArg, "query", "headers", linesArg, formBody, formText}

type copied struct {
	args, changes map[string]any
	identity, on  string
}

type badCopies struct {
	rule, text string
}

func (b *badCopies) Error() string { return b.text }

func refuseCopies(format string, args ...any) *badCopies {
	return &badCopies{rule: "EXE-01", text: fmt.Sprintf(format, args...)}
}

var burstArgsSchema = map[string]any{
	"type": "object",
	"properties": map[string]any{
		"method":   map[string]any{"type": "string", "enum": methods},
		"path":     map[string]any{"type": "string"},
		"query":    map[string]any{"type": "object", "additionalProperties": scalar},
		"headers":  map[string]any{"type": "object", "additionalProperties": scalar},
		linesArg:   headerLinesSchema,
		formBody:   true,
		formText:   map[string]any{"type": "string"},
		chunkedArg: map[string]any{"type": "boolean"},
		hostArg:    map[string]any{"type": "string"},
		copiesArg:  true,
	},
	"required":             []string{"method", "path", copiesArg},
	"additionalProperties": false,
}

var burstFactSchema = map[string]any{
	"type":                 "object",
	"properties":           map[string]any{"answers": map[string]any{"type": "array", "minItems": minCopies, "items": factSchema}},
	"required":             []string{"answers"},
	"additionalProperties": false,
}

func copiesOf(args map[string]any) ([]copied, *badCopies) {
	base := maps.Clone(args)
	delete(base, copiesArg)
	var changes []map[string]any
	switch c := args[copiesArg].(type) {
	case json.Number:
		n, err := c.Int64()
		if err != nil || n < minCopies || n > maxCopies {
			return nil, refuseCopies("%s must be a whole number from %d to %d, or a list of that many changes, not %s", copiesArg, minCopies, maxCopies, show(c))
		}
		changes = make([]map[string]any, n)
	case []any:
		if len(c) < minCopies || len(c) > maxCopies {
			return nil, refuseCopies("%s lists %d requests; a burst sends %d to %d", copiesArg, len(c), minCopies, maxCopies)
		}
		for i, e := range c {
			m, ok := e.(map[string]any)
			if !ok {
				return nil, refuseCopies("%s[%d] must be an object of what this copy changes ({} for nothing), not %s", copiesArg, i, show(e))
			}
			for _, k := range slices.Sorted(maps.Keys(m)) {
				if !slices.Contains(copyKeys, k) {
					if k == variantArg {
						return nil, &badCopies{rule: "AUTH-06", text: fmt.Sprintf("%s[%d] has a %s; a credential variant is sent by %s, whose status the step expects, and a burst takes none", copiesArg, i, variantArg, opRequest)}
					}
					return nil, refuseCopies("%s[%d] has %q; a copy changes only %s", copiesArg, i, k, strings.Join(copyKeys, ", "))
				}
				if why := copyProblem(k, m[k]); why != "" {
					return nil, refuseCopies("%s[%d].%s%s", copiesArg, i, k, why)
				}
			}
			changes = append(changes, m)
		}
	default:
		return nil, refuseCopies("%s must be a whole number from %d to %d, or a list of that many changes, not %s", copiesArg, minCopies, maxCopies, show(c))
	}
	out := make([]copied, len(changes))
	for i, m := range changes {
		c := maps.Clone(base)
		if m[formBody] != nil {
			delete(c, formText)
		}
		if m[formText] != nil {
			delete(c, formBody)
		}
		maps.Copy(c, m)
		identity, _ := m[identityArg].(string)
		on, _ := m[onArg].(string)
		delete(c, identityArg)
		delete(c, onArg)
		out[i] = copied{args: c, changes: m, identity: identity, on: on}
	}
	return out, nil
}

func (c copied) kind() [4]string {
	method, _ := c.args[methodArg].(string)
	path, _ := c.args[pathArg].(string)
	return [4]string{method, path, c.identity, c.on}
}

func differ(copies []copied) bool {
	return slices.ContainsFunc(copies, func(c copied) bool { return c.kind() != copies[0].kind() })
}

func copyProblem(key string, v any) string {
	scalars := func(m map[string]any) string {
		for _, k := range slices.Sorted(maps.Keys(m)) {
			if _, err := text(m[k]); err != nil {
				return fmt.Sprintf(".%s: %v", k, err)
			}
		}
		return ""
	}
	switch key {
	case methodArg:
		if m, _ := v.(string); !knownMethod(m) {
			return fmt.Sprintf(": unsupported method %s; use one of %s", show(v), strings.Join(methods, ", "))
		}
	case pathArg, identityArg, onArg:
		if s, _ := v.(string); s == "" {
			return " must be text, not " + show(v)
		}
	case "query", "headers":
		m, ok := v.(map[string]any)
		if !ok {
			return " must be an object of names and values, not " + show(v)
		}
		return scalars(m)
	case formText:
		if _, ok := v.(string); !ok {
			return " must be text, not " + show(v)
		}
	case linesArg:
		list, _ := v.([]any)
		if len(list) == 0 {
			return " must be a list of { name, value }, not " + show(v)
		}
		for i, l := range list {
			m, _ := l.(map[string]any)
			_, named := m["name"].(string)
			if _, err := text(m["value"]); !named || err != nil || len(m) != 2 {
				return fmt.Sprintf("[%d] must be { name, value }, not %s", i, show(l))
			}
		}
	}
	return ""
}

func (d *driver) validateBurst(p protocol.ValidateParams) protocol.ValidateResult {
	v := &validation{d: d, r: protocol.ValidateResult{Kind: protocol.KindAct, Problems: []protocol.Problem{}, Refs: []string{}}}
	args, isObject := p.Args.(map[string]any)
	if !isObject {
		v.add("EXE-01", "$.with", "with must be an object with method, path and %s", copiesArg)
		return v.r
	}
	v.r.Refs = uniqueSorted(refNames(args))
	if method, _ := args[methodArg].(string); args[methodArg] != nil && !knownMethod(method) {
		v.add("EXE-01", "$.with.method", "unsupported method %s; use one of %s", show(args[methodArg]), strings.Join(methods, ", "))
	}
	copies, bad := copiesOf(args)
	if bad != nil {
		v.add(bad.rule, "$.with."+copiesArg, "%v", bad)
		return v.r
	}
	reads := !slices.ContainsFunc(copies, func(c copied) bool {
		method, _ := c.args[methodArg].(string)
		return !observes(method)
	})
	if reads {
		v.r.Kind = protocol.KindObserve
		v.r.StateCheck = new(false)
	}
	seen := map[protocol.Problem]bool{}
	for i, c := range copies {
		one := &validation{d: d}
		method, _ := c.args[methodArg].(string)
		path, _ := c.args[pathArg].(string)
		declared := readRequest{method: method}
		if !refs.Has(path) {
			declared.path = refs.Literal(path)
		}
		declaredDestructive := d.policy.destructive[declared]
		if declaredDestructive {
			v.r.Uses = uniqueSorted(append(v.r.Uses, destructiveEntry(declared)))
		}
		one.checkRequest(c.args, method, p.Files, declaredDestructive)
		for _, pr := range one.r.Problems {
			for _, k := range slices.Sorted(maps.Keys(c.changes)) {
				if rest, ok := strings.CutPrefix(pr.Path, "$.with."+k); ok && (rest == "" || rest[0] == '.' || rest[0] == '[') {
					pr.Path = fmt.Sprintf("$.with.%s[%d].%s%s", copiesArg, i, k, rest)
				}
			}
			if !seen[pr] {
				seen[pr] = true
				v.r.Problems = append(v.r.Problems, pr)
			}
		}
		switch {
		case reads:
			v.r.FixedTarget = v.r.FixedTarget || one.r.FixedTarget
			v.r.Targets = uniqueSorted(append(v.r.Targets, one.r.Targets...))
			v.r.ExactTargets = uniqueSorted(append(v.r.ExactTargets, one.r.ExactTargets...))
		case !observes(method):
			change := protocol.Change{Destructive: destructive(method) || declaredDestructive, FixedTarget: one.r.FixedTarget, Targets: one.r.Targets, ExactTargets: one.r.ExactTargets}
			if !slices.ContainsFunc(v.r.Changes, func(ch protocol.Change) bool { return reflect.DeepEqual(ch, change) }) {
				v.r.Changes = append(v.r.Changes, change)
			}
		}
	}
	if p.Variant != "" {
		v.add("AUTH-06", "$.variant", "a credential variant is sent by %s, whose status the step expects; a burst takes none", opRequest)
	}
	var ex expectation
	if p.Expect != nil {
		if err := protocol.Decode(p.Expect, &ex); err != nil {
			v.add("EXE-03", "$.expect", "expect can't be read: %v", err)
			return v.r
		}
	}
	v.checkClaims(ex)
	switch missing := unclaimed(ex, len(copies)); {
	case !claimsStatuses(ex):
		v.add("EXE-03", "$.expect", "a burst must say what its answers' statuses are: claim them on %s, such as count: { %s: { where: { status: 201 }, is: 1 } } or any, or equal on one answer's, such as %s[0].status", answersPath, answersPath, answersPath)
	case differ(copies) && len(missing) > 0:
		v.add("EXE-03", "$.expect", "the copies send different requests, so each answer's status must be claimed, and nothing claims that of %s: give equal on %s[%d].status, or count claims on %s for different statuses whose is adds up to all %d copies; for an answer that may rightly be one of several, give matches, such as \"201|403\", with a pattern that no 5xx status meets", copyNames(missing), answersPath, missing[0], answersPath, len(copies))
	}
	return v.r
}

func copyNames(at []int) string {
	names := make([]string, len(at))
	for i, n := range at {
		names[i] = fmt.Sprintf("%s[%d]", copiesArg, n)
	}
	return strings.Join(names, ", ")
}

func unclaimed(ex expectation, copies int) []int {
	claimed, least := map[int]bool{}, map[int]int{}
	for _, p := range slices.Sorted(maps.Keys(ex.Equal)) {
		at, one := answerAt(p, copies)
		if status, valid := httpStatus(ex.Equal[p]); valid && one && !claimed[at] {
			claimed[at] = true
			least[status]++
		}
	}
	for _, p := range slices.Sorted(maps.Keys(ex.Matches)) {
		pattern, _ := ex.Matches[p].(string)
		if at, one := answerAt(p, copies); one && refusesServerErrors(pattern) {
			claimed[at] = true
		}
	}
	for _, c := range answerClaims(ex.Count) {
		where, _ := c["where"].(map[string]any)
		status, valid := httpStatus(statusClaim(where))
		is, _ := c["is"].(json.Number)
		if n, err := is.Int64(); valid && err == nil {
			least[status] = max(least[status], int(min(n, maxCopies)))
		}
	}
	counted := 0
	for _, n := range least {
		counted += n
	}
	if counted >= copies {
		return nil
	}
	var out []int
	for i := range copies {
		if !claimed[i] {
			out = append(out, i)
		}
	}
	return out
}

func answerAt(path string, copies int) (int, bool) {
	segs, err := jsonpath.ParseQuery(path)
	if err != nil || !answerStatus(segs) || !segs[1].IsIndex {
		return 0, false
	}
	at := segs[1].Index
	if at < 0 {
		at += copies
	}
	return at, at >= 0 && at < copies
}

func refusesServerErrors(pattern string) bool {
	re, err := regexp.Compile("^(?:" + pattern + ")$")
	if err != nil || refs.Has(pattern) {
		return false
	}
	for status := http.StatusInternalServerError; status < 600; status++ {
		if re.MatchString(strconv.Itoa(status)) {
			return false
		}
	}
	return true
}

func answerStatus(segs []jsonpath.Segment) bool {
	return len(segs) == 3 && !segs[0].IsIndex && segs[0].Name == "answers" && segs[2].Name == "status"
}

func answerClaims(claims map[string]any) []map[string]any {
	var list []any
	switch c := claims[answersPath].(type) {
	case []any:
		list = c
	case map[string]any:
		list = []any{c}
	}
	var out []map[string]any
	for _, c := range list {
		if m, ok := c.(map[string]any); ok {
			out = append(out, m)
		}
	}
	return out
}

func statusClaim(claim map[string]any) any {
	if x, bare := claim["status"]; bare {
		return x
	}
	return claim[statusPath]
}

func claimsStatuses(ex expectation) bool {
	for _, p := range slices.Sorted(maps.Keys(ex.Equal)) {
		segs, err := jsonpath.ParseQuery(p)
		if err == nil && answerStatus(segs) {
			return true
		}
	}
	return slices.ContainsFunc(answerClaims(ex.Any), func(c map[string]any) bool { return statusClaim(c) != nil }) ||
		slices.ContainsFunc(answerClaims(ex.Count), func(c map[string]any) bool {
			where, _ := c["where"].(map[string]any)
			return statusClaim(where) != nil
		})
}

func (c copied) sender(cred *protocol.Credential) string {
	who := ""
	switch {
	case c.identity != "":
		who = " as " + c.identity
	case cred != nil:
		who = " as " + cred.Identity
	}
	if c.on != "" {
		who += " on " + c.on
	}
	return who
}

func tally(statuses map[int]int) string {
	var counts []string
	for _, code := range slices.Sorted(maps.Keys(statuses)) {
		counts = append(counts, fmt.Sprintf("%d x%d", code, statuses[code]))
	}
	return strings.Join(counts, ", ")
}

func (d *driver) burst(ctx context.Context, p protocol.CallParams) (protocol.CallResult, error) {
	fail := func(format string, args ...any) (protocol.CallResult, error) {
		return protocol.CallResult{}, protocol.Errorf(protocol.CauseInvalidRequest, format, args...)
	}
	var args map[string]any
	if err := protocol.Decode(p.Args, &args); err != nil {
		return fail("burst: %v", err)
	}
	copies, bad := copiesOf(args)
	if bad != nil {
		return fail("burst: %v", bad)
	}
	outs := make([]outgoing, len(copies))
	jars := make([]*trackedJar, len(copies))
	labels := make([]string, len(copies))
	mixed := differ(copies)
	for i, c := range copies {
		var a requestArgs
		if err := protocol.Decode(c.args, &a); err != nil {
			return fail("burst: request %d: %v", i, err)
		}
		cred, handle := p.Credential, p.Handle
		if c.identity != "" {
			own, given := p.Identities[c.identity]
			if !given {
				return fail("burst: request %d: the call holds no credential for identity %q; none was sent", i, c.identity)
			}
			cred = own
		}
		if c.on != "" {
			own, given := p.Handles[c.on]
			if !given {
				return fail("burst: request %d: the call holds no handle %q; none was sent", i, c.on)
			}
			handle = own
		}
		var err error
		if outs[i], err = d.build(ctx, a, cred, nil); err != nil {
			return fail("burst: request %d: %v; none was sent", i, err)
		}
		if handle != "" {
			if jars[i], err = d.jars.lookup(handle); err != nil {
				return protocol.CallResult{}, err
			}
			for _, c := range jars[i].Cookies(outs[i].req.URL) {
				outs[i].req.AddCookie(c)
			}
		}
		labels[i] = outs[i].req.Method + " " + outs[i].target
		if mixed {
			labels[i] += c.sender(cred)
		}
	}
	type answer struct {
		resp *http.Response
		body []byte
		err  *protocol.Error
	}
	client, done := d.clientAtOnce(ctx, outs[0].req.URL, len(outs))
	defer done()
	answers := make([]answer, len(outs))
	limit := maxBodyBytes / len(outs)
	gate := make(chan struct{})
	var wg sync.WaitGroup
	for i := range outs {
		wg.Go(func() {
			<-gate
			resp, err := client.Do(outs[i].req)
			if err != nil {
				answers[i].err = protocol.Errorf(requestCause(err), "request failed: %v%s", err, tlsHint(err))
				return
			}
			defer resp.Body.Close()
			if jars[i] != nil {
				jars[i].SetCookies(outs[i].req.URL, resp.Cookies())
			}
			body, err := io.ReadAll(io.LimitReader(resp.Body, int64(limit)+1))
			switch {
			case err != nil:
				answers[i].err = protocol.Errorf(readCause(err), "%d: reading the response: %v", resp.StatusCode, err)
			case len(body) > limit:
				answers[i].err = protocol.Errorf(protocol.CauseResponseTooLarge, "%d: the response body is larger than %d bytes, the most one of %d answers may hold", resp.StatusCode, limit, len(outs))
			default:
				answers[i].resp, answers[i].body = resp, body
			}
		})
	}
	start := time.Now()
	close(gate)
	wg.Wait()
	took := time.Since(start).Milliseconds()
	facts := make([]any, len(answers))
	for i, an := range answers {
		if an.err != nil {
			return protocol.CallResult{}, protocol.Errorf(an.err.Data.Cause, "%s: request %d of the %d sent at once: %v", labels[i], i, len(outs), an.err)
		}
		facts[i] = fact(an.resp, an.body)
	}
	statuses := map[string]map[int]int{}
	var kinds []string
	var sent, shown strings.Builder
	for i, an := range answers {
		kind := labels[0]
		if mixed {
			kind = labels[i]
			fmt.Fprintf(&sent, "[%d] %s\n%s\n", i, kind, d.requestExcerpt(outs[i]))
			fmt.Fprintf(&shown, "[%d] %s\n%s\n", i, kind, d.responseExcerpt(an.resp, an.body))
		} else {
			fmt.Fprintf(&shown, "[%d] %s\n", i, d.responseExcerpt(an.resp, an.body))
		}
		if statuses[kind] == nil {
			statuses[kind] = map[int]int{}
			kinds = append(kinds, kind)
		}
		statuses[kind][an.resp.StatusCode]++
	}
	summary := fmt.Sprintf("%s, %s at once -> %s", labels[0], plural.Count(len(outs), "request"), tally(statuses[labels[0]]))
	request := d.requestExcerpt(outs[0])
	if mixed {
		parts := make([]string, 0, shownKinds)
		for _, kind := range kinds[:min(len(kinds), shownKinds)] {
			got := tally(statuses[kind])
			if status, once := strings.CutSuffix(got, " x1"); once && len(statuses[kind]) == 1 {
				got = status
			}
			parts = append(parts, kind+" -> "+got)
		}
		if more := len(kinds) - len(parts); more > 0 {
			parts = append(parts, fmt.Sprintf("and %d more", more))
		}
		summary = fmt.Sprintf("%s at once: %s", plural.Count(len(outs), "request"), strings.Join(parts, "; "))
		request = excerpt([]byte(sent.String()))
	}
	return protocol.CallResult{
		Fact: map[string]any{"answers": facts},
		Evidence: protocol.Evidence{
			Summary:         summary,
			RequestExcerpt:  request,
			ResponseExcerpt: excerpt([]byte(shown.String())),
			DurationMS:      took,
		},
	}, nil
}
