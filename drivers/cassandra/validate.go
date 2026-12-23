package cassandra

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/bezmoradi/proctor/protocol"
	"github.com/bezmoradi/proctor/protocol/refs"
	"github.com/bezmoradi/proctor/protocol/schema"
	"github.com/bezmoradi/proctor/protocol/stepcheck"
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
		add("FIX-03", "$.do", "database checks are verification steps; setup goes through the application, so move this read into a scenario's steps")
	}
	m, _ := p.Args.(map[string]any)
	var c *conn
	if name, ok := m["connection"].(string); ok {
		if c = d.conns[name]; c == nil {
			add("INT-12", "$.with.connection", "Cassandra connection %q is not declared in the driver's policy in proctor.yaml; declare it under the policy's connections, or name a declared one", name)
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
		r.Problems = append(r.Problems, stepcheck.QueryText("cassandra", s, "a database query's args", path)...)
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
	r.Problems = append(r.Problems, stepcheck.Rows(p.Expect, p.Save)...)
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
	if slices.Contains(c.tables, s.table) {
		return ""
	}
	return fmt.Sprintf("the query reads %s.%s, which connection %s doesn't declare (it declares %s); add the table to the connection's tables in proctor.yaml", c.keyspace, s.table, c.name, strings.Join(c.tables, ", "))
}
