package model

import (
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/bezmoradi/proctor/protocol/refs"
	"go.yaml.in/yaml/v3"
)

type Table struct {
	ID           string            `yaml:"id"`
	Name         string            `yaml:"name"`
	Setup        []Step            `yaml:"setup"`
	Do           string            `yaml:"do"`
	Identity     string            `yaml:"identity"`
	Variant      string            `yaml:"variant"`
	With         yaml.Node         `yaml:"with,omitempty"`
	Expect       yaml.Node         `yaml:"expect"`
	Eventually   *Within           `yaml:"eventually,omitempty"`
	Consistently *Window           `yaml:"consistently,omitempty"`
	Never        *Window           `yaml:"never,omitempty"`
	Timeout      string            `yaml:"timeout,omitempty"`
	Wait         string            `yaml:"wait,omitempty"`
	Repeat       *Repeat           `yaml:"repeat,omitempty"`
	Steps        []yaml.Node       `yaml:"steps,omitempty"`
	Columns      []string          `yaml:"columns"`
	Rows         []yaml.Node       `yaml:"rows"`
	Waive        map[string]Waiver `yaml:"waive"`
	Cleanup      []yaml.Node       `yaml:"cleanup,omitempty"`
	Teardown     []yaml.Node       `yaml:"teardown,omitempty"`
	ExpectLogs   []LogExpectation  `yaml:"expect_logs,omitempty"`
	Covers       yaml.Node         `yaml:"covers,omitempty"`
	Transcript   yaml.Node         `yaml:"transcript,omitempty"`
	ApprovedLog  yaml.Node         `yaml:"approved_log,omitempty"`
	OS           yaml.Node         `yaml:"os,omitempty"`
}

type TableCase struct {
	Table      string
	Key        string
	Group      string
	GroupKey   string
	RunScope   string
	Columns    []string
	Cells      []string
	First      bool
	FirstRow   bool
	Last       bool
	Multi      bool
	RowCleanup bool
	Canon      []byte
}

var columnName = regexp.MustCompile(`^[a-z_][a-z0-9_]*$`)

const rowPrefix = "row."

func rowColumns(s string) []string {
	names, _ := refs.Names(s)
	var out []string
	for _, n := range names {
		if col, isRow := strings.CutPrefix(n, rowPrefix); isRow {
			out = append(out, col)
		}
	}
	return out
}

var (
	rowStepFields    = map[string]bool{"identity": true, "variant": true, "with": true, "expect": true}
	rowCleanupFields = map[string]bool{"identity": true, "variant": true, "with": true, "expect": true, "expect_one_of": true}
	singleStepKeys   = []string{"do", "identity", "variant", "with", "expect", "eventually", "consistently", "never", "timeout", "wait", "repeat", "waive"}
	decodeLine       = regexp.MustCompile(`line \d+: `)
)

type rowRef struct {
	col   string
	field string
	key   bool
	fill  bool
}

func templateRefs(n *yaml.Node, fields map[string]bool, cleanup bool) []rowRef {
	var out []rowRef
	if n.Kind != yaml.MappingNode {
		return nil
	}
	note := func(v *yaml.Node, field string, isKey, fill bool) {
		for _, col := range rowColumns(v.Value) {
			out = append(out, rowRef{col: col, field: field, key: isKey, fill: fill && !isKey})
		}
	}
	for i := 0; i+1 < len(n.Content); i += 2 {
		k, v := n.Content[i], n.Content[i+1]
		note(k, k.Value, true, false)
		switch {
		case fields[k.Value]:
			walkScalars(v, func(s *yaml.Node, isKey bool) { note(s, k.Value, isKey, true) })
		case cleanup && k.Value == "retry" && v.Kind == yaml.MappingNode:
			for j := 0; j+1 < len(v.Content); j += 2 {
				rk, rv := v.Content[j], v.Content[j+1]
				note(rk, "retry", true, false)
				walkScalars(rv, func(s *yaml.Node, isKey bool) { note(s, "retry."+rk.Value, isKey, rk.Value == "while") })
			}
		default:
			walkScalars(v, func(s *yaml.Node, isKey bool) { note(s, k.Value, isKey, false) })
		}
	}
	return out
}

func nodeField(n *yaml.Node, key string) *yaml.Node {
	if n.Kind != yaml.MappingNode {
		return nil
	}
	for i := 0; i+1 < len(n.Content); i += 2 {
		if n.Content[i].Value == key {
			return n.Content[i+1]
		}
	}
	return nil
}

func nodeID(n *yaml.Node) string {
	if v := nodeField(n, "id"); v != nil && v.Kind == yaml.ScalarNode {
		return v.Value
	}
	return ""
}

func stepLabel(list string, i int, n *yaml.Node) string {
	if id := nodeID(n); id != "" {
		return fmt.Sprintf("%s[%d] (%s)", list, i, id)
	}
	return fmt.Sprintf("%s[%d]", list, i)
}

func decodeStep(n *yaml.Node, decode func([]byte, any) error) (Step, error) {
	var st Step
	err := decodeNode(n, &st, decode)
	if err != nil {
		msg := strings.ReplaceAll(decodeLine.ReplaceAllString(err.Error(), ""), " in the top level", " in a step")
		return st, fmt.Errorf("line %d: %s", n.Line, msg)
	}
	return st, nil
}

func (s *Spec) ExpandTables(decode func([]byte, any) error) []Problem {
	var probs []Problem
	add := func(rule, format string, args ...any) {
		probs = append(probs, Problem{Rule: rule, Message: fmt.Sprintf(format, args...)})
	}
	type setupGroup struct {
		label, key string
		steps      []Step
		teardown   []Step
	}
	seen := map[string]bool{}
	scopes := map[string]string{}
	firstSeen := map[string]bool{}
	for ti := range s.Tables {
		t := &s.Tables[ti]
		expanded := false
		key := fmt.Sprintf("tables[%d]", ti)
		where, label := key, key
		if t.ID != "" {
			where, label = "table "+t.ID, t.ID
		}
		g := setupGroup{label: label, key: key, steps: t.Setup}
		badTeardown := false
		if t.Teardown != nil {
			td, ok := tableTeardown(t, where, decode, add)
			g.teardown, badTeardown = td, !ok
		}
		if t.ID != "" {
			if seen[t.ID] {
				add("INT-02", "%s: table id %q is used twice in this specification; give each table an id of its own", where, t.ID)
			}
			seen[t.ID] = true
		}
		st := g.steps
		if strings.TrimSpace(t.Name) == "" {
			add("EXE-01", "%s: name is required", where)
		}
		multi := t.Steps != nil
		if multi {
			var given []string
			for _, k := range singleStepKeys {
				if t.hasStepKey(k) {
					given = append(given, k)
				}
			}
			if len(given) > 0 {
				add("TBL-01", "%s: steps lists each row's steps, so the table can't also have %s; move %s into the steps", where, joinAnd(given), pronoun(len(given)))
				continue
			}
			if len(t.Steps) == 0 {
				add("TBL-01", "%s: steps lists no steps; give each row at least one step, or use do and expect for a row of one step", where)
				continue
			}
		} else {
			if strings.TrimSpace(t.Do) == "" {
				add("EXE-01", "%s: do is required (or steps, for rows of several steps)", where)
				continue
			}
			if len(rowColumns(t.Do)) > 0 {
				add("TBL-05", "%s: ${row...} can't be used in do; write the operation itself, and put what changes from row to row in with", where)
				continue
			}
			if t.Expect.Kind != yaml.MappingNode {
				add("EXE-01", "%s: expect is required, as a mapping", where)
				continue
			}
		}
		if len(t.Columns) == 0 {
			if len(t.Rows) == 0 {
				add("TBL-01", "%s: columns are required; the first column is the case id. This entry has no columns or rows, so it looks like a scenario; did you mean to put it under scenarios:?", where)
				continue
			}
			add("TBL-01", "%s: columns are required; the first column is the case id", where)
			continue
		}
		colIndex := map[string]int{}
		for i, c := range t.Columns {
			if !columnName.MatchString(c) {
				add("TBL-01", "%s: invalid column name %q (lower case letters, digits and _)", where, c)
			}
			if _, dup := colIndex[c]; dup {
				add("TBL-01", "%s: column %q is listed twice; list it once", where, c)
			}
			colIndex[c] = i
		}
		used := map[string]bool{}
		bad := badTeardown
		reported := map[string]bool{}
		checkRef := func(at string, r rowRef, allowed string) bool {
			msg := ""
			i, known := colIndex[r.col]
			switch {
			case r.key:
				msg = fmt.Sprintf("${row.%s} can't be used in a key; write the key itself", r.col)
			case !r.fill:
				msg = fmt.Sprintf("${row.%s} can't be used in %s; only %s are filled in for each row", r.col, r.field, allowed)
			case !known:
				msg = fmt.Sprintf("${row.%s} isn't one of the columns (%s); name one of them, or add the column", r.col, strings.Join(t.Columns, ", "))
			case i == 0:
				msg = fmt.Sprintf("${row.%s} is the case id column; it can't be used in a step, so add a column for the value", r.col)
			}
			if msg == "" {
				return true
			}
			if k := at + "\x00" + msg; !reported[k] {
				reported[k] = true
				add("TBL-05", "%s: %s", at, msg)
			}
			bad = true
			return false
		}
		if multi {
			for i := range t.Steps {
				n := &t.Steps[i]
				at := where + " " + stepLabel("steps", i, n)
				if n.Kind != yaml.MappingNode {
					add("INT-15", "%s: a step is a mapping, not %s", at, nodeKind(n))
					bad = true
					continue
				}
				for _, r := range templateRefs(n, rowStepFields, false) {
					if checkRef(at, r, "identity, variant, with and expect") {
						used[r.col] = true
					}
				}
			}
		} else {
			texts := []*yaml.Node{{Kind: yaml.ScalarNode, Value: t.Identity}, {Kind: yaml.ScalarNode, Value: t.Variant}}
			for _, n := range append(texts, &t.With, &t.Expect) {
				walkScalars(n, func(v *yaml.Node, isKey bool) {
					for _, col := range rowColumns(v.Value) {
						if checkRef(where, rowRef{col: col, key: isKey, fill: true}, "") {
							used[col] = true
						}
					}
				})
			}
		}
		rowCleanup := false
		for i := range t.Cleanup {
			n := &t.Cleanup[i]
			at := where + " " + stepLabel("cleanup", i, n)
			if n.Kind != yaml.MappingNode {
				add("INT-15", "%s: a step is a mapping, not %s", at, nodeKind(n))
				bad = true
				continue
			}
			for _, r := range templateRefs(n, rowCleanupFields, true) {
				if checkRef(at, r, "identity, variant, with, expect, expect_one_of and retry's while") {
					rowCleanup = true
				}
			}
		}
		unclosed := false
		templates := []*yaml.Node{{Kind: yaml.ScalarNode, Value: t.Identity}, {Kind: yaml.ScalarNode, Value: t.Variant}, &t.With, &t.Expect}
		for i := range t.Steps {
			templates = append(templates, &t.Steps[i])
		}
		for i := range t.Cleanup {
			templates = append(templates, &t.Cleanup[i])
		}
		for _, n := range templates {
			if err := unclosedRef(n); err != nil {
				add("EXE-02", "%s: %v", where, err)
				unclosed, bad = true, true
				break
			}
		}
		for _, c := range t.Columns[1:] {
			if used[c] || unclosed {
				continue
			}
			if multi {
				add("TBL-01", "%s: column %q isn't used by the identity, variant, with or expect of any of the steps; use it in a step, or remove the column", where, c)
			} else {
				add("TBL-01", "%s: column %q isn't used by identity, variant, with or expect; use it, or remove the column", where, c)
			}
			bad = true
		}
		if len(t.Rows) == 0 {
			add("TBL-01", "%s: at least one row is required", where)
			continue
		}
		if bad {
			continue
		}
		base := *t
		base.Rows = nil
		failed := map[string]bool{}
		fail := func(rule, caseID, at string, err error) {
			if k := at + "\x00" + err.Error(); !failed[k] {
				failed[k] = true
				add(rule, "%s case %s %s: %v", where, caseID, at, err)
			}
		}
		for ri := range t.Rows {
			row := &t.Rows[ri]
			rw := fmt.Sprintf("%s rows[%d]", where, ri)
			if row.Kind != yaml.SequenceNode {
				add("TBL-03", "%s: a row is a list of cells, one per column", rw)
				continue
			}
			if len(row.Content) != len(t.Columns) {
				add("TBL-03", "%s: has %d cells, but the table has %d columns; give one cell per column", rw, len(row.Content), len(t.Columns))
				continue
			}
			idCell := row.Content[0]
			if idCell.Kind != yaml.ScalarNode || idCell.Value == "" {
				add("TBL-01", "%s: the first cell must be the case id", rw)
				continue
			}
			caseID := idCell.Value
			cells := map[string]*yaml.Node{}
			display := make([]string, len(row.Content))
			ok := true
			for i, c := range row.Content {
				cells[t.Columns[i]] = c
				if c.Kind == yaml.ScalarNode {
					display[i] = c.Value
				} else {
					b, err := yaml.Marshal(flow(c))
					if err != nil {
						ok = false
					}
					display[i] = strings.TrimSpace(string(b))
				}
				if len(rowColumns(display[i])) > 0 {
					add("TBL-05", "%s: a cell can't refer to another cell (%s); write the value itself", rw, display[i])
					ok = false
				}
			}
			if !ok {
				continue
			}
			var steps []Step
			if multi {
				steps, ok = rowSteps(t.Steps, "steps", cells, caseID, decode, fail)
			} else {
				var step Step
				step, ok = t.singleStep(cells, caseID, decode, add)
				steps = []Step{step}
			}
			if !ok {
				continue
			}
			var cleanup []Step
			if t.Cleanup != nil {
				if cleanup, ok = rowSteps(t.Cleanup, "cleanup", cells, caseID, decode, fail); !ok {
					continue
				}
				if cleanup == nil {
					cleanup = []Step{}
				}
			}
			canon, err := yaml.Marshal(struct {
				Table    Table      `yaml:"table"`
				Setup    []Step     `yaml:"setup"`
				Teardown []Step     `yaml:"teardown,omitempty"`
				Row      *yaml.Node `yaml:"row"`
			}{cleanTable(base), st, g.teardown, clean(row)})
			if err != nil {
				add("INT-15", "case %s: %v", caseID, err)
				continue
			}
			if scopes[g.key] == "" {
				scopes[g.key] = caseID
			}
			s.Scenarios = append(s.Scenarios, Scenario{
				ID:          caseID,
				Name:        t.Name,
				Setup:       st,
				Steps:       steps,
				Cleanup:     cleanup,
				Teardown:    g.teardown,
				ExpectLogs:  t.ExpectLogs,
				Transcript:  t.Transcript,
				ApprovedLog: t.ApprovedLog,
				OS:          t.OS,
				Case: &TableCase{Table: t.ID, Key: key, Group: g.label, GroupKey: g.key, RunScope: scopes[g.key],
					Columns: t.Columns, Cells: display, First: !firstSeen[g.key], FirstRow: !expanded, Multi: multi, RowCleanup: rowCleanup, Canon: canon},
			})
			firstSeen[g.key] = true
			expanded = true
		}
	}
	last := map[string]bool{}
	for _, v := range slices.Backward(s.Scenarios) {
		if c := v.Case; c != nil && !last[c.GroupKey] {
			last[c.GroupKey] = true
			c.Last = true
		}
	}
	return probs
}

func joinAnd(list []string) string {
	if len(list) < 2 {
		return strings.Join(list, "")
	}
	return strings.Join(list[:len(list)-1], ", ") + " and " + list[len(list)-1]
}

func pronoun(n int) string {
	if n == 1 {
		return "it"
	}
	return "them"
}

func (t *Table) hasStepKey(k string) bool {
	switch k {
	case "do":
		return t.Do != ""
	case "identity":
		return t.Identity != ""
	case "variant":
		return t.Variant != ""
	case "with":
		return t.With.Kind != 0
	case "expect":
		return t.Expect.Kind != 0
	case "eventually":
		return t.Eventually != nil
	case "consistently":
		return t.Consistently != nil
	case "never":
		return t.Never != nil
	case "timeout":
		return t.Timeout != ""
	case "wait":
		return t.Wait != ""
	case "repeat":
		return t.Repeat != nil
	case "waive":
		return t.Waive != nil
	}
	return false
}

func (t *Table) singleStep(cells map[string]*yaml.Node, caseID string, decode func([]byte, any) error, add func(string, string, ...any)) (Step, bool) {
	step := Step{ID: "case", Do: t.Do, Waive: t.Waive, Expect: &Expect{},
		Eventually: t.Eventually, Consistently: t.Consistently, Never: t.Never, Timeout: t.Timeout, Wait: t.Wait, Repeat: t.Repeat}
	var err error
	if step.Identity, err = substituteText(t.Identity, cells); err != nil {
		add("TBL-05", "case %s: identity: %v", caseID, err)
		return step, false
	}
	if step.Variant, err = substituteText(t.Variant, cells); err != nil {
		add("TBL-05", "case %s: variant: %v", caseID, err)
		return step, false
	}
	if t.With.Kind != 0 {
		with, err := substitute(&t.With, cells)
		if err != nil {
			add("TBL-05", "case %s: with: %v", caseID, err)
			return step, false
		}
		if err := decodeNode(with, &step.With, decode); err != nil {
			add("INT-15", "case %s: with: %v", caseID, err)
			return step, false
		}
	}
	exp, err := substitute(&t.Expect, cells)
	if err != nil {
		add("TBL-05", "case %s: expect: %v", caseID, err)
		return step, false
	}
	if err := decodeNode(exp, step.Expect, decode); err != nil {
		add("INT-15", "case %s: expect: %v", caseID, err)
		return step, false
	}
	return step, true
}

func rowSteps(nodes []yaml.Node, list string, cells map[string]*yaml.Node, caseID string, decode func([]byte, any) error, fail func(rule, caseID, at string, err error)) ([]Step, bool) {
	var out []Step
	for i := range nodes {
		at := stepLabel(list, i, &nodes[i])
		n, err := substitute(&nodes[i], cells)
		if err != nil {
			fail("TBL-05", caseID, at, err)
			return nil, false
		}
		n.Line = nodes[i].Line
		st, err := decodeStep(n, decode)
		if err != nil {
			fail("INT-15", caseID, at, err)
			return nil, false
		}
		out = append(out, st)
	}
	return out, true
}

func tableTeardown(t *Table, where string, decode func([]byte, any) error, add func(string, string, ...any)) ([]Step, bool) {
	if len(t.Teardown) == 0 {
		add("EXE-14", "%s: teardown lists no steps; remove it", where)
		return nil, false
	}
	setupSaves := map[string]bool{}
	for _, st := range t.Setup {
		for name := range st.Save {
			setupSaves[name] = true
		}
	}
	rowSaves := map[string]string{}
	for i := range t.Steps {
		if sv := nodeField(&t.Steps[i], "save"); sv != nil && sv.Kind == yaml.MappingNode {
			for j := 0; j < len(sv.Content); j += 2 {
				if name := sv.Content[j].Value; !setupSaves[name] && rowSaves[name] == "" {
					rowSaves[name] = nodeID(&t.Steps[i])
				}
			}
		}
	}
	ok := true
	var out []Step
	for i := range t.Teardown {
		n := &t.Teardown[i]
		at := where + " " + stepLabel("teardown", i, n)
		seen := map[string]bool{}
		walkScalars(n, func(v *yaml.Node, _ bool) {
			names, _ := refs.Names(v.Value)
			for _, name := range names {
				if seen[name] {
					continue
				}
				seen[name] = true
				if col, isRow := strings.CutPrefix(name, rowPrefix); isRow {
					add("TBL-05", "%s: ${row.%s} can't be used in teardown, which runs once, after the table's last row; a step that undoes what one row made belongs in cleanup, which runs after each row", at, col)
					ok = false
				} else if by, saved := rowSaves[name]; saved {
					add("TBL-05", "%s: ${%s} is saved by step %s of each row, but teardown runs once, after the table's last row, so it can use only what setup saves; undo what a row made in cleanup, which runs after each row", at, name, by)
					ok = false
				}
			}
		})
		if !ok {
			continue
		}
		st, err := decodeStep(n, decode)
		if err != nil {
			add("INT-15", "%s: %v", at, err)
			ok = false
			continue
		}
		out = append(out, st)
	}
	return out, ok
}

func (c *TableCase) Label() string {
	if c.Table != "" {
		return c.Table
	}
	return c.Key
}

func unclosedRef(n *yaml.Node) error {
	var first error
	walkScalars(n, func(v *yaml.Node, _ bool) {
		if _, err := refs.Scan(v.Value); err != nil && first == nil {
			first = err
		}
	})
	return first
}

func walkScalars(n *yaml.Node, f func(*yaml.Node, bool)) {
	switch n.Kind {
	case yaml.ScalarNode:
		f(n, false)
	case yaml.MappingNode:
		for i := 0; i+1 < len(n.Content); i += 2 {
			f(n.Content[i], true)
			walkScalars(n.Content[i+1], f)
		}
	default:
		for _, c := range n.Content {
			walkScalars(c, f)
		}
	}
}

func substitute(n *yaml.Node, cells map[string]*yaml.Node) (*yaml.Node, error) {
	if n.Kind == yaml.ScalarNode {
		if name, whole := refs.Whole(n.Value); whole && strings.HasPrefix(name, rowPrefix) {
			return clean(cells[strings.TrimPrefix(name, rowPrefix)]), nil
		}
		v, err := joinCells(n.Value, cells)
		if err != nil {
			return nil, err
		}
		out := clean(n)
		if v != n.Value {
			out.Value, out.Tag, out.Style = v, "!!str", 0
		}
		return out, nil
	}
	out := &yaml.Node{Kind: n.Kind, Tag: n.Tag, Style: n.Style}
	for i, c := range n.Content {
		if n.Kind == yaml.MappingNode && i%2 == 0 {
			out.Content = append(out.Content, clean(c))
			continue
		}
		sc, err := substitute(c, cells)
		if err != nil {
			return nil, err
		}
		out.Content = append(out.Content, sc)
	}
	return out, nil
}

func joinCells(s string, cells map[string]*yaml.Node) (string, error) {
	toks, _ := refs.Scan(s)
	parts := make([]string, len(toks))
	fromCell := make([]bool, len(toks))
	for i, t := range toks {
		parts[i] = t.Raw
		col, isRow := strings.CutPrefix(t.Name, rowPrefix)
		if !t.Ref || !isRow {
			continue
		}
		c := cells[col]
		if c.Kind != yaml.ScalarNode {
			return "", fmt.Errorf("${%s} is part of a longer text, so its cell must be a single value, not a list or mapping", t.Name)
		}
		parts[i], fromCell[i] = c.Value, true
	}
	rest := ""
	for i := len(parts) - 1; i >= 0; i-- {
		if fromCell[i] && opensReference(rest) {
			parts[i] += strings.Repeat("$", len(parts[i])-len(strings.TrimRight(parts[i], "$")))
		}
		rest = parts[i] + rest
	}
	return rest, nil
}

func opensReference(s string) bool {
	s = strings.TrimLeft(s, "$")
	return strings.HasPrefix(s, "{")
}

func substituteText(s string, cells map[string]*yaml.Node) (string, error) {
	out, err := substitute(&yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: s}, cells)
	if err != nil {
		return "", err
	}
	if out.Kind != yaml.ScalarNode {
		return "", fmt.Errorf("%s must be a single value, not a list or mapping", s)
	}
	return out.Value, nil
}

func clean(n *yaml.Node) *yaml.Node {
	out := &yaml.Node{Kind: n.Kind, Tag: n.Tag, Value: n.Value, Style: n.Style &^ yaml.FlowStyle}
	for _, c := range n.Content {
		out.Content = append(out.Content, clean(c))
	}
	return out
}

func flow(n *yaml.Node) *yaml.Node {
	out := clean(n)
	var set func(*yaml.Node)
	set = func(m *yaml.Node) {
		if m.Kind == yaml.MappingNode || m.Kind == yaml.SequenceNode {
			m.Style |= yaml.FlowStyle
		}
		for _, c := range m.Content {
			set(c)
		}
	}
	set(out)
	return out
}

func cleanTable(t Table) Table {
	t.Covers = yaml.Node{}
	if t.With.Kind != 0 {
		t.With = *clean(&t.With)
	}
	if t.Expect.Kind != 0 {
		t.Expect = *clean(&t.Expect)
	}
	for _, list := range []*[]yaml.Node{&t.Steps, &t.Cleanup, &t.Teardown} {
		if *list == nil {
			continue
		}
		out := make([]yaml.Node, len(*list))
		for i := range *list {
			out[i] = *clean(&(*list)[i])
		}
		*list = out
	}
	return t
}

func decodeNode(n *yaml.Node, v any, decode func([]byte, any) error) error {
	b, err := yaml.Marshal(n)
	if err != nil {
		return err
	}
	return decode(b, v)
}
