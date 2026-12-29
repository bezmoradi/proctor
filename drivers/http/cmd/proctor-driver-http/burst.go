package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net/http"
	"slices"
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
	minCopies   = 2
	maxCopies   = 50
	answersPath = "$.answers"
)

var copyKeys = []string{"query", "headers", linesArg, formBody, formText}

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

func copiesOf(args map[string]any) ([]map[string]any, []map[string]any, error) {
	base := maps.Clone(args)
	delete(base, copiesArg)
	var changes []map[string]any
	switch c := args[copiesArg].(type) {
	case json.Number:
		n, err := c.Int64()
		if err != nil || n < minCopies || n > maxCopies {
			return nil, nil, fmt.Errorf("%s must be a whole number from %d to %d, or a list of that many changes, not %s", copiesArg, minCopies, maxCopies, show(c))
		}
		changes = make([]map[string]any, n)
	case []any:
		if len(c) < minCopies || len(c) > maxCopies {
			return nil, nil, fmt.Errorf("%s lists %d requests; a burst sends %d to %d", copiesArg, len(c), minCopies, maxCopies)
		}
		for i, e := range c {
			m, ok := e.(map[string]any)
			if !ok {
				return nil, nil, fmt.Errorf("%s[%d] must be an object of what this copy changes ({} for nothing), not %s", copiesArg, i, show(e))
			}
			for _, k := range slices.Sorted(maps.Keys(m)) {
				if !slices.Contains(copyKeys, k) {
					return nil, nil, fmt.Errorf("%s[%d] has %q; a copy changes only %s", copiesArg, i, k, strings.Join(copyKeys, ", "))
				}
				if why := copyProblem(k, m[k]); why != "" {
					return nil, nil, fmt.Errorf("%s[%d].%s%s", copiesArg, i, k, why)
				}
			}
			changes = append(changes, m)
		}
	default:
		return nil, nil, fmt.Errorf("%s must be a whole number from %d to %d, or a list of that many changes, not %s", copiesArg, minCopies, maxCopies, show(c))
	}
	out := make([]map[string]any, len(changes))
	for i, m := range changes {
		out[i] = maps.Clone(base)
		if m[formBody] != nil {
			delete(out[i], formText)
		}
		if m[formText] != nil {
			delete(out[i], formBody)
		}
		maps.Copy(out[i], m)
	}
	return out, changes, nil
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
	method, _ := args["method"].(string)
	if knownMethod(method) {
		if observes(method) {
			v.r.Kind = protocol.KindObserve
			v.r.StateCheck = new(false)
		}
	} else if args["method"] != nil {
		v.add("EXE-01", "$.with.method", "unsupported method %s; use one of %s", show(args["method"]), strings.Join(methods, ", "))
	}
	path, _ := args["path"].(string)
	declared := readRequest{method: method}
	if !refs.Has(path) {
		declared.path = refs.Literal(path)
	}
	declaredDestructive := d.policy.destructive[declared]
	v.r.Destructive = destructive(method) || declaredDestructive
	if declaredDestructive {
		v.r.Uses = []string{destructiveEntry(declared)}
	}
	copies, changes, err := copiesOf(args)
	if err != nil {
		v.add("EXE-01", "$.with."+copiesArg, "%v", err)
		return v.r
	}
	seen := map[protocol.Problem]bool{}
	for i, c := range copies {
		one := &validation{d: d}
		one.checkRequest(c, method, p.Files, declaredDestructive)
		for _, pr := range one.r.Problems {
			for _, k := range slices.Sorted(maps.Keys(changes[i])) {
				if rest, ok := strings.CutPrefix(pr.Path, "$.with."+k); ok && (rest == "" || rest[0] == '.' || rest[0] == '[') {
					pr.Path = fmt.Sprintf("$.with.%s[%d].%s%s", copiesArg, i, k, rest)
				}
			}
			if !seen[pr] {
				seen[pr] = true
				v.r.Problems = append(v.r.Problems, pr)
			}
		}
		v.r.FixedTarget = v.r.FixedTarget || one.r.FixedTarget
		v.r.Targets = uniqueSorted(append(v.r.Targets, one.r.Targets...))
		v.r.ExactTargets = uniqueSorted(append(v.r.ExactTargets, one.r.ExactTargets...))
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
	if !claimsStatuses(ex) {
		v.add("EXE-03", "$.expect", "a burst must say what its answers' statuses are: claim them on %s, such as count: { %s: { where: { status: 201 }, is: 1 } } or any, or equal on one answer's, such as %s[0].status", answersPath, answersPath, answersPath)
	}
	return v.r
}

func claimsStatuses(ex expectation) bool {
	for _, p := range slices.Sorted(maps.Keys(ex.Equal)) {
		segs, err := jsonpath.ParseQuery(p)
		if err == nil && len(segs) == 3 && !segs[0].IsIndex && segs[0].Name == "answers" && segs[2].Name == "status" {
			return true
		}
	}
	named := func(claims map[string]any, where bool) bool {
		var list []any
		switch c := claims[answersPath].(type) {
		case []any:
			list = c
		case map[string]any:
			list = []any{c}
		}
		return slices.ContainsFunc(list, func(c any) bool {
			m, _ := c.(map[string]any)
			if where {
				m, _ = m["where"].(map[string]any)
			}
			_, bare := m["status"]
			_, rooted := m[statusPath]
			return bare || rooted
		})
	}
	return named(ex.Any, false) || named(ex.Count, true)
}

func (d *driver) burst(ctx context.Context, p protocol.CallParams) (protocol.CallResult, error) {
	fail := func(format string, args ...any) (protocol.CallResult, error) {
		return protocol.CallResult{}, protocol.Errorf(protocol.CauseInvalidRequest, format, args...)
	}
	var args map[string]any
	if err := protocol.Decode(p.Args, &args); err != nil {
		return fail("burst: %v", err)
	}
	copies, _, err := copiesOf(args)
	if err != nil {
		return fail("burst: %v", err)
	}
	var jar *trackedJar
	if p.Handle != "" {
		if jar, err = d.jars.lookup(p.Handle); err != nil {
			return protocol.CallResult{}, err
		}
	}
	outs := make([]outgoing, len(copies))
	for i, c := range copies {
		var a requestArgs
		if err := protocol.Decode(c, &a); err != nil {
			return fail("burst: request %d: %v", i, err)
		}
		if outs[i], err = d.build(ctx, a, p.Credential, nil); err != nil {
			return fail("burst: request %d: %v; none was sent", i, err)
		}
		if jar != nil {
			for _, c := range jar.Cookies(outs[i].req.URL) {
				outs[i].req.AddCookie(c)
			}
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
			if jar != nil {
				jar.SetCookies(outs[i].req.URL, resp.Cookies())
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
	statuses := map[int]int{}
	for i, an := range answers {
		if an.err != nil {
			return protocol.CallResult{}, protocol.Errorf(an.err.Data.Cause, "%s %s: request %d of the %d sent at once: %v", outs[i].req.Method, outs[i].target, i, len(outs), an.err)
		}
		facts[i] = fact(an.resp, an.body)
		statuses[an.resp.StatusCode]++
	}
	var counts []string
	for _, code := range slices.Sorted(maps.Keys(statuses)) {
		counts = append(counts, fmt.Sprintf("%d x%d", code, statuses[code]))
	}
	var shown strings.Builder
	for i, an := range answers {
		fmt.Fprintf(&shown, "[%d] %s\n", i, d.responseExcerpt(an.resp, an.body))
	}
	return protocol.CallResult{
		Fact: map[string]any{"answers": facts},
		Evidence: protocol.Evidence{
			Summary:         fmt.Sprintf("%s %s, %s at once -> %s", outs[0].req.Method, outs[0].target, plural.Count(len(outs), "request"), strings.Join(counts, ", ")),
			RequestExcerpt:  d.requestExcerpt(outs[0]),
			ResponseExcerpt: excerpt([]byte(shown.String())),
			DurationMS:      took,
		},
	}, nil
}
