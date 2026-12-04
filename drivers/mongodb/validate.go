package mongodb

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"github.com/bezmoradi/proctor/protocol"
	"github.com/bezmoradi/proctor/protocol/jsonpath"
	"github.com/bezmoradi/proctor/protocol/refs"
	"github.com/bezmoradi/proctor/protocol/schema"
)

const (
	secretRefusal = "${%s} can't stand in %s: the mongodb driver takes a secret in no argument; a declared secret may stand only in an argument that takes one, as the key of ${hmac...}, and in excludes and differs (Proctor's docs/reference/specifications.md, \"Where a secret may stand\")"
	fillRefusal   = "${%s} can't stand in %s: ${fill(N)} may stand only in an http request's body or headers, a ws.connect's headers, a ws.send's json or text, or a browser.fill value"
)

const (
	MaxDocuments = 1000
	maxDepth     = 100
	countPath    = "$.count"
	firstDoc     = "$.documents[0]."
)

var (
	varName  = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
	fillRE   = regexp.MustCompile(`^fill\(([1-9][0-9]{0,7})\)$`)
	secretRE = regexp.MustCompile(`^secret\.([A-Za-z_][A-Za-z0-9_]*)$`)
)

var javaScript = map[string]bool{"$where": true, "$function": true, "$accumulator": true, "$code": true}

type validation struct {
	r protocol.ValidateResult
}

func (v *validation) add(rule, path, format string, args ...any) {
	v.r.Problems = append(v.r.Problems, protocol.Problem{Rule: rule, Message: fmt.Sprintf(format, args...), Path: path})
}

func (d *Driver) Validate(ctx context.Context, p protocol.ValidateParams) (protocol.ValidateResult, error) {
	v := &validation{r: protocol.ValidateResult{Kind: protocol.KindObserve}}
	argsSchema := FindArgs
	switch p.Op {
	case OpFind:
	case OpCount:
		argsSchema = CountArgs
	default:
		v.add("EXE-01", "$.do", "unknown operation %q; the mongodb driver has %q and %q", p.Op, OpFind, OpCount)
		return v.r, nil
	}
	v.r.Refs = refs.NamesIn(p.Args)
	for _, msg := range schema.Check(argsSchema, p.Args, schema.AllowRefs) {
		v.add(ArgRule, "$.with", "%s", msg)
	}
	if p.Setup {
		v.add("FIX-03", "$.do", "database checks are verification steps; setup goes through the application")
	}
	m, _ := p.Args.(map[string]any)
	d.target(v, m)
	if f, ok := m["filter"].(map[string]any); ok {
		v.document("$.with.filter", f, 0, true)
		if !refs.Has(mustJSON(f)) {
			if _, err := toBSON(f); err != nil {
				v.add(ArgRule, "$.with.filter", "filter isn't valid Extended JSON: %v", err)
			}
		}
	}
	if p.Op == OpFind {
		v.findArgs(m)
	}
	if matchers(p.Expect) == 0 {
		v.add("EXE-03", "$.expect", "a database check needs at least one expectation")
	}
	v.save(p)
	return v.r, nil
}

func (d *Driver) target(v *validation, m map[string]any) {
	name, ok := m["connection"].(string)
	if !ok {
		return
	}
	if refs.Has(name) {
		v.add(ArgRule, "$.with.connection", "connection must name a connection from the policy literally, not through ${...}")
		return
	}
	c := d.conns[name]
	if c == nil {
		v.add(TargetRule, "$.with.connection", "MongoDB connection %q is not declared in the mongodb driver's policy in proctor.yaml (connections: %s)", name, strings.Join(d.names, ", "))
		return
	}
	v.r.Problems = append(v.r.Problems, d.problems[name]...)
	v.r.TimeoutMS, v.r.TimeoutFrom = c.timeout.Milliseconds(), fmt.Sprintf("connection %s's timeout", name)
	coll, ok := m["collection"].(string)
	if !ok {
		return
	}
	switch {
	case refs.Has(coll):
		v.add(ArgRule, "$.with.collection", "collection must name a declared collection literally, not through ${...}")
	case !c.declares(coll):
		v.add(TargetRule, "$.with.collection", "collection %q isn't declared for connection %s in the mongodb driver's policy in proctor.yaml (collections: %s)", coll, name, strings.Join(c.collections, ", "))
	default:
		key := entryKey(name, coll)
		v.r.Targets, v.r.Uses = []string{key}, []string{key}
	}
}

func (c *conn) declares(coll string) bool {
	for _, d := range c.collections {
		if d == coll {
			return true
		}
	}
	return false
}

func (v *validation) document(path string, val any, depth int, valueRefs bool) {
	if depth > maxDepth {
		v.add(ArgRule, path, "nests deeper than %d levels", maxDepth)
		return
	}
	switch t := val.(type) {
	case map[string]any:
		for _, k := range sortedKeys(t) {
			child := jsonpath.Child(path, k)
			switch {
			case strings.Contains(k, "${"):
				v.add(ArgRule, child, "a key can't hold ${...}: field names and operators are written as they are, and only values take references")
			case javaScript[k]:
				v.add(ArgRule, child, "%s runs JavaScript on the server, which the mongodb driver never sends; write the condition with query operators, or $expr with aggregation operators", k)
			case strings.ContainsRune(k, 0):
				v.add(ArgRule, child, "a key can't hold a NUL character")
			}
			v.document(child, t[k], depth+1, valueRefs)
		}
	case []any:
		for i, e := range t {
			v.document(fmt.Sprintf("%s[%d]", path, i), e, depth+1, valueRefs)
		}
	case string:
		if !refs.Has(t) {
			return
		}
		if !valueRefs {
			v.add(ArgRule, path, "can't hold ${...}: it shapes the fact, so write it as it is")
			return
		}
		names, err := references(t)
		if err != nil {
			v.add("HTTP-02", path, "%v", err)
			return
		}
		for _, n := range names {
			switch {
			case secretRE.MatchString(n):
				v.add("HTTP-02", path, secretRefusal, n, "a database query's filter")
			case isFill(n):
				v.add("HTTP-02", path, fillRefusal, n, "a database query's filter")
			}
		}
	}
}

func (v *validation) findArgs(m map[string]any) {
	if pr, ok := m["projection"].(map[string]any); ok {
		v.document("$.with.projection", pr, 0, false)
		if len(pr) == 0 {
			v.add(ArgRule, "$.with.projection", "projection is empty; leave it out to read whole documents")
		}
	}
	if s, ok := m["sort"].([]any); ok {
		if len(s) == 0 {
			v.add(ArgRule, "$.with.sort", "sort is empty; leave it out, or list fields as [{ field: 1 }, { other: -1 }]")
		}
		seen := map[string]bool{}
		for i, e := range s {
			path := fmt.Sprintf("$.with.sort[%d]", i)
			field, _, err := sortKey(e)
			if err != nil {
				v.add(ArgRule, path, "%v", err)
				continue
			}
			if seen[field] {
				v.add(ArgRule, path, "sort names %s twice", field)
			}
			seen[field] = true
		}
	}
	if raw, present := m["limit"]; present {
		if _, err := limitOf(raw); err != nil {
			v.add(ArgRule, "$.with.limit", "%v", err)
		}
	}
}

func sortKey(e any) (string, int, error) {
	o, ok := e.(map[string]any)
	if !ok || len(o) != 1 {
		return "", 0, fmt.Errorf("each sort entry is one field and its direction, as { created_at: -1 }")
	}
	for k, val := range o {
		if k == "" || strings.HasPrefix(k, "$") || strings.Contains(k, "${") || strings.ContainsRune(k, 0) {
			return "", 0, fmt.Errorf("sort field %q must be a field name written as it is, not an operator or a reference", k)
		}
		n, isNum := val.(json.Number)
		switch {
		case isNum && n.String() == "1":
			return k, 1, nil
		case isNum && n.String() == "-1":
			return k, -1, nil
		}
		return "", 0, fmt.Errorf("sort field %s takes 1 (ascending) or -1 (descending)", k)
	}
	return "", 0, nil
}

func limitOf(raw any) (int64, error) {
	n, ok := raw.(json.Number)
	if !ok {
		return 0, fmt.Errorf("limit must be a whole number from 1 to %d written as it is, not a reference", MaxDocuments)
	}
	i, err := strconv.ParseInt(n.String(), 10, 64)
	if err != nil || i < 1 || i > MaxDocuments {
		return 0, fmt.Errorf("limit must be a whole number from 1 to %d, not %s", MaxDocuments, n)
	}
	return i, nil
}

func (v *validation) save(p protocol.ValidateParams) {
	if len(p.Save) == 0 {
		return
	}
	if p.Op == OpCount {
		for _, name := range sortedKeys(p.Save) {
			if c, err := jsonpath.Canonical(p.Save[name]); err != nil || c != countPath {
				v.add("EXE-02", "$.save", "save %s: a mongodb.count step can save only %s, not %q", name, countPath, p.Save[name])
			}
		}
		return
	}
	if !oneDocument(p.Expect) {
		v.add("EXE-02", "$.save", "a mongodb.find step can save values only when it expects exactly one document (expect.equal[%q]: 1)", countPath)
	}
	for _, name := range sortedKeys(p.Save) {
		if !inFirstDocument(p.Save[name]) {
			v.add("EXE-02", "$.save", "save %s: %q must name a field of the only document, as %s<field> or %s['<field>']", name, p.Save[name], firstDoc, strings.TrimSuffix(firstDoc, "."))
		}
	}
}

func inFirstDocument(path string) bool {
	segs, err := jsonpath.Parse(path)
	return err == nil && len(segs) >= 3 && jsonpath.String(segs[:2])+"." == firstDoc && !segs[2].IsIndex
}

func oneDocument(expect any) bool {
	m, _ := expect.(map[string]any)
	equal, _ := m["equal"].(map[string]any)
	n, ok := equal[countPath].(json.Number)
	if !ok {
		return false
	}
	i, err := strconv.ParseInt(n.String(), 10, 64)
	return err == nil && i == 1
}

func matchers(expect any) int {
	m, _ := expect.(map[string]any)
	n := 0
	for _, val := range m {
		switch t := val.(type) {
		case map[string]any:
			n += len(t)
		case []any:
			n += len(t)
		}
	}
	return n
}

func references(s string) ([]string, error) {
	var names []string
	found, err := refs.Names(s)
	if err != nil {
		return nil, err
	}
	for _, m := range found {
		if m != "run.id" && !varName.MatchString(m) && !isFill(m) && !secretRE.MatchString(m) && !refs.Computed(m) {
			return nil, fmt.Errorf("unsupported reference ${%s}: supported are ${run.id}, ${fill(N)}, ${secret.name} and ${name} for values saved by earlier steps", m)
		}
		names = append(names, m)
	}
	return names, nil
}

func isFill(ref string) bool {
	m := fillRE.FindStringSubmatch(ref)
	if m == nil {
		return false
	}
	n, err := strconv.Atoi(m[1])
	return err == nil && n <= 16<<20
}

func mustJSON(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		return ""
	}
	return string(b)
}
