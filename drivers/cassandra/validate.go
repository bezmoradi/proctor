package cassandra

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/bezmoradi/proctor/protocol"
	"github.com/bezmoradi/proctor/protocol/jsonpath"
	"github.com/bezmoradi/proctor/protocol/refs"
	"github.com/bezmoradi/proctor/protocol/schema"
)

const (
	secretRefusal = "${%s} can't stand in %s: the cassandra driver takes a secret in no argument; a declared secret may stand only in an argument that takes one, as the key of ${hmac...}, and in excludes and differs (Proctor's docs/reference/specifications.md, \"Where a secret may stand\")"
	fillRefusal   = "${%s} can't stand in %s: ${fill(N)} may stand only in an http request's body or headers, a ws.connect's headers, a ws.send's json or text, or a browser.fill value"
)

var (
	varName  = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
	fillRE   = regexp.MustCompile(`^fill\(([1-9][0-9]{0,7})\)$`)
	secretRE = regexp.MustCompile(`^secret\.([A-Za-z_][A-Za-z0-9_]*)$`)
)

const (
	rowCountPath   = "$.row_count"
	firstRowPrefix = "$.rows[0]."
)

func (d *Driver) Validate(ctx context.Context, p protocol.ValidateParams) (protocol.ValidateResult, error) {
	r := protocol.ValidateResult{Kind: protocol.KindObserve}
	add := func(rule, path, format string, args ...any) {
		r.Problems = append(r.Problems, protocol.Problem{Rule: rule, Message: fmt.Sprintf(format, args...), Path: path})
	}
	if p.Op != OpQuery {
		add("EXE-01", "$.do", "unknown operation %q; the cassandra driver has only %q", p.Op, OpQuery)
		return r, nil
	}
	r.Refs = refs.NamesIn(p.Args)
	for _, msg := range schema.Check(ArgsSchema, p.Args, schema.AllowRefs) {
		add(ruleQuery, "$.with", "%s", msg)
	}
	if p.Setup {
		add("FIX-03", "$.do", "database checks are verification steps; setup goes through the application")
	}
	m, _ := p.Args.(map[string]any)
	var c *conn
	if name, ok := m["connection"].(string); ok {
		if c = d.conns[name]; c == nil {
			add("INT-12", "$.with.connection", "Cassandra connection %q is not declared in the driver's policy in proctor.yaml", name)
		} else {
			r.Targets = []string{name}
			r.TimeoutMS, r.TimeoutFrom = c.timeout.Milliseconds(), fmt.Sprintf("connection %s's timeout", name)
		}
	}
	args, argsOK := m["args"].([]any)
	if _, given := m["args"]; !given {
		argsOK = true
	}
	if q, ok := m["query"].(string); ok {
		switch {
		case strings.TrimSpace(q) == "":
			add(ruleQuery, "$.with.query", "query is required")
		case refs.Has(q):
			add(ruleQuery, "$.with.query", "query can't contain ${...}; pass values as args, one for each ? in the query")
		case strings.ContainsRune(q, 0):
			add(ruleQuery, "$.with.query", "query contains a NUL character")
		default:
			sel, err := parseSelect(q)
			if err != nil {
				add(ruleStatement, "$.with.query", "%v", err)
				break
			}
			if c != nil {
				if why := c.tableProblem(sel); why != "" {
					add(ruleTables, "$.with.query", "%s", why)
				} else {
					r.Uses = []string{tableEntry(c.name, sel.table)}
					r.Targets = []string{c.name + "/" + sel.table}
				}
			}
			if argsOK && sel.markers != len(args) {
				add(ruleQuery, "$.with.args", "%s", markerProblem(sel.markers, len(args)))
			}
		}
	}
	checkRefs := func(path, s string) {
		names, err := references(s)
		if err != nil {
			add("HTTP-02", path, "%v", err)
			return
		}
		for _, n := range names {
			switch {
			case secretRE.MatchString(n):
				add("HTTP-02", path, secretRefusal, n, "a database query's args")
			case isFill(n):
				add("HTTP-02", path, fillRefusal, n, "a database query's args")
			}
		}
	}
	for i, a := range args {
		path := fmt.Sprintf("$.with.args[%d]", i)
		switch t := a.(type) {
		case nil, bool, json.Number:
		case []any:
			for j, e := range t {
				at := fmt.Sprintf("%s[%d]", path, j)
				switch s := e.(type) {
				case nil, bool, json.Number:
				case string:
					checkRefs(at, s)
				default:
					add(ruleQuery, at, "args[%d][%d] must be a string, number, boolean or null", i, j)
				}
			}
		case string:
			checkRefs(path, t)
		default:
			add(ruleQuery, path, "args[%d] must be a string, number, boolean, null or a list of them for an IN ? or a list or set column", i)
		}
	}
	if matchers(p.Expect) == 0 {
		add("EXE-03", "$.expect", "a database check needs at least one expectation")
	}
	if len(p.Save) > 0 && !oneRow(p.Expect) {
		add("EXE-02", "$.save", "a database check can save values only when it expects exactly one row (expect.equal[%q]: 1)", rowCountPath)
	}
	for _, name := range sortedNames(p.Save) {
		if !firstRowColumn(p.Save[name]) {
			add("EXE-02", "$.save", "save %s: %q must name a column of the only row, as %s<column> or %s['<column>']", name, p.Save[name], firstRowPrefix, strings.TrimSuffix(firstRowPrefix, "."))
		}
	}
	return r, nil
}

func systemKeyspace(ks string) bool {
	return ks == "system" || strings.HasPrefix(ks, "system_")
}

func (c *conn) tableProblem(s selectStmt) string {
	if s.keyspace != "" && s.keyspace != c.keyspace && systemKeyspace(s.keyspace) {
		return fmt.Sprintf("the query reads %s.%s, in keyspace %s, one of Cassandra's own, which the driver never reads; read the application's tables in keyspace %s instead", s.keyspace, s.table, s.keyspace, c.keyspace)
	}
	if s.keyspace != "" && s.keyspace != c.keyspace {
		return fmt.Sprintf("the query reads %s.%s, in keyspace %s, but connection %s reads keyspace %s; declare another connection for keyspace %s in the cassandra driver's policy in proctor.yaml", s.keyspace, s.table, s.keyspace, c.name, c.keyspace, s.keyspace)
	}
	for _, t := range c.tables {
		if t == s.table {
			return ""
		}
	}
	return fmt.Sprintf("the query reads %s.%s, which connection %s doesn't declare (it declares %s); add the table to the connection's tables in proctor.yaml", c.keyspace, s.table, c.name, strings.Join(c.tables, ", "))
}

func firstRowColumn(path string) bool {
	segs, err := jsonpath.Parse(path)
	return err == nil && len(segs) >= 3 && jsonpath.String(segs[:2])+"." == firstRowPrefix && !segs[2].IsIndex
}

func oneRow(expect any) bool {
	m, _ := expect.(map[string]any)
	equal, _ := m["equal"].(map[string]any)
	n, ok := equal[rowCountPath].(json.Number)
	if !ok {
		return false
	}
	i, err := strconv.ParseInt(n.String(), 10, 64)
	return err == nil && i == 1
}

func sortedNames(m map[string]string) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func matchers(expect any) int {
	m, _ := expect.(map[string]any)
	n := 0
	for _, v := range m {
		switch t := v.(type) {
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
