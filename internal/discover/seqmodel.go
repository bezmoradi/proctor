package discover

import (
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"

	"go.yaml.in/yaml/v3"

	"github.com/bezmoradi/proctor/protocol/plural"
	"proctor/internal/expr"
	"proctor/internal/model"
)

const (
	roleWrite  = "write"
	roleDelete = "delete"
	roleMove   = "move"
	roleRead   = "read"
)

type seqStep struct {
	op   string
	args map[string]value
}

func (en *seqEntry) argNames(op string) []string {
	return slices.Sorted(maps.Keys(en.cfg.Arguments[op]))
}

func (en *seqEntry) role(op string) string {
	m := en.cfg.Model
	switch {
	case m == nil:
		return ""
	case slices.Contains(m.Writes, op):
		return roleWrite
	case slices.Contains(m.Deletes, op):
		return roleDelete
	case m.Moves[op] != nil:
		return roleMove
	}
	if _, ok := m.Reads[op]; ok {
		return roleRead
	}
	return ""
}

func (en *seqEntry) token(s seqStep) (string, error) {
	names := en.argNames(s.op)
	if len(names) == 0 {
		return s.op, nil
	}
	m := &yaml.Node{Kind: yaml.MappingNode, Style: yaml.FlowStyle}
	for _, n := range names {
		cell, err := en.cols[n].cell(s.args[n], "", false)
		if err != nil {
			return "", fmt.Errorf("step %s: %w", s.op, err)
		}
		m.Content = append(m.Content, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: n}, cell)
	}
	text, err := flow(m)
	if err != nil {
		return "", fmt.Errorf("step %s: %w", s.op, err)
	}
	return s.op + " " + text, nil
}

func opOf(tok string) string {
	op, _, _ := strings.Cut(tok, " ")
	return op
}

func (en *seqEntry) parse(tok string) (seqStep, error) {
	op, rest, has := strings.Cut(tok, " ")
	names := en.argNames(op)
	s := seqStep{op: op}
	if !has {
		if len(names) > 0 {
			return s, fmt.Errorf("%s has no arguments, but sequence entry %s gives it %s", op, en.cfg.ID, strings.Join(names, ", "))
		}
		return s, nil
	}
	if len(names) == 0 {
		return s, fmt.Errorf("%s has arguments, but sequence entry %s gives it none", op, en.cfg.ID)
	}
	var doc yaml.Node
	if err := yaml.Unmarshal([]byte(rest), &doc); err != nil {
		return s, fmt.Errorf("%s's arguments don't parse: %v", op, err)
	}
	if len(doc.Content) != 1 || doc.Content[0].Kind != yaml.MappingNode {
		return s, fmt.Errorf("%s's arguments aren't a mapping", op)
	}
	m := doc.Content[0]
	s.args = map[string]value{}
	for i := 0; i+1 < len(m.Content); i += 2 {
		name := m.Content[i].Value
		col := en.cols[name]
		if !slices.Contains(names, name) || col == nil {
			return s, fmt.Errorf("%s has an argument %s, which sequence entry %s doesn't give it", op, name, en.cfg.ID)
		}
		if _, dup := s.args[name]; dup {
			return s, fmt.Errorf("%s gives argument %s twice", op, name)
		}
		v, err := col.parse(m.Content[i+1])
		if err != nil {
			return s, fmt.Errorf("%s argument %s: %v", op, name, err)
		}
		s.args[name] = v
	}
	if len(s.args) != len(names) {
		return s, fmt.Errorf("%s needs the arguments %s", op, strings.Join(names, ", "))
	}
	return s, nil
}

func (c *column) parse(n *yaml.Node) (value, error) {
	switch d := c.dom; {
	case d.Int != nil:
		var v int64
		if err := n.Decode(&v); err != nil {
			return value{}, fmt.Errorf("%q isn't a whole number", n.Value)
		}
		if v < *d.Int.Min || v > *d.Int.Max {
			return value{}, fmt.Errorf("%d is outside %d to %d", v, *d.Int.Min, *d.Int.Max)
		}
		return value{num: v}, nil
	case d.Text != nil:
		if n.Kind != yaml.ScalarNode || n.ShortTag() != "!!str" {
			return value{}, fmt.Errorf("%q isn't text", n.Value)
		}
		t := []rune(n.Value)
		if len(t) < *d.Text.Min || len(t) > *d.Text.Max {
			return value{}, fmt.Errorf("%q has %s, outside %d to %d", n.Value, plural.Count(len(t), "character"), *d.Text.Min, *d.Text.Max)
		}
		for _, r := range t {
			if !c.listed(r) {
				return value{}, fmt.Errorf("%q holds %q, which none of the domain's classes gives", n.Value, r)
			}
		}
		return value{text: t}, nil
	case d.Enum != nil:
		key, err := model.CellKey(n)
		if err != nil {
			return value{}, err
		}
		for i := range d.Enum.Values {
			if k, err := model.CellKey(&d.Enum.Values[i]); err == nil && k == key {
				return value{index: i}, nil
			}
		}
		return value{}, fmt.Errorf("%s isn't one of the enum's values", model.ShowCell(key))
	}
	return value{}, fmt.Errorf("a file domain can't give a sequence's argument")
}

func (c *column) listed(r rune) bool {
	for _, cls := range c.dom.Text.Classes {
		switch {
		case cls == classAscii && isAscii(r),
			cls == classUnicode && r >= unicodeFrom,
			cls == classControl && isControl(r),
			cls == classSpaces && r == ' ':
			return true
		}
	}
	return false
}

func (c *column) written(v value) (any, error) {
	switch d := c.dom; {
	case d.Text != nil:
		return literal(string(v.text)), nil
	case d.List != nil:
		out := make([]any, len(v.items))
		for i, x := range v.items {
			w, err := c.item().written(x)
			if err != nil {
				return nil, err
			}
			out[i] = w
		}
		return out, nil
	}
	return c.plain(v)
}

func (c *column) plain(v value) (any, error) {
	switch d := c.dom; {
	case d.Int != nil:
		return int(v.num), nil
	case d.Text != nil:
		return string(v.text), nil
	case d.List != nil:
		out := make([]any, len(v.items))
		for i, x := range v.items {
			p, err := c.item().plain(x)
			if err != nil {
				return nil, err
			}
			out[i] = p
		}
		return out, nil
	}
	var out any
	if err := c.dom.Enum.Values[v.index].Decode(&out); err != nil {
		return nil, err
	}
	return out, nil
}

func (en *seqEntry) draw(g *gen, op string, drawn map[string][]value) seqStep {
	s := seqStep{op: op}
	names := en.argNames(op)
	if len(names) == 0 {
		return s
	}
	s.args = map[string]value{}
	for _, n := range names {
		col := en.cols[n]
		if en.targets[n] == nil {
			en.targets[n] = col.targets(g, 0)
		}
		switch t, before := en.targets[n], drawn[n]; {
		case len(before) > 0 && g.intn(4) == 0:
			s.args[n] = before[g.intn(len(before))]
		case len(t) > 0 && g.intn(4) == 0:
			s.args[n] = t[g.intn(len(t))](g)
		default:
			s.args[n] = col.random(g)
		}
		drawn[n] = append(drawn[n], s.args[n])
	}
	return s
}

func (en *seqEntry) steps(toks []string) ([]seqStep, error) {
	out := make([]seqStep, len(toks))
	for i, t := range toks {
		s, err := en.parse(t)
		if err != nil {
			return nil, fmt.Errorf("step %d: %w", i+1, err)
		}
		out[i] = s
	}
	return out, nil
}

func (en *seqEntry) argumentTexts(ops []string) ([]string, error) {
	steps, err := en.steps(ops)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, st := range steps {
		for _, name := range en.argNames(st.op) {
			v, err := en.cols[name].plain(st.args[name])
			if err != nil {
				return nil, err
			}
			out = append(out, expr.ToText(v))
		}
	}
	return out, nil
}

func (en *seqEntry) bind(st *model.Step, s seqStep, state map[string]any) error {
	paths := en.cfg.Arguments[s.op]
	got := map[string]any{}
	for _, name := range en.argNames(s.op) {
		col := en.cols[name]
		v, err := col.written(s.args[name])
		if err != nil {
			return err
		}
		got[name] = v
		p, err := expr.ParsePath(paths[name])
		if err != nil {
			return err
		}
		lit, err := p.ValueAt(st.With)
		if err != nil {
			return fmt.Errorf("step %s: with %w", st.ID, err)
		}
		put := v
		if _, text := lit.(string); text {
			if n, ok := v.(int); ok {
				put = strconv.Itoa(n)
			}
		}
		if st.With, err = p.SetAt(st.With, put); err != nil {
			return fmt.Errorf("step %s: with %w", st.ID, err)
		}
	}
	switch en.role(s.op) {
	case roleWrite:
		state[keyOf(got[model.ModelKey])] = got[model.ModelValue]
	case roleDelete:
		delete(state, keyOf(got[model.ModelKey]))
	case roleMove:
		if _, to := en.move(s.op, keyOf(got[model.ModelKey]), state); to == model.MoveRefused {
			st.Expect = en.cfg.Model.Refused
		}
	case roleRead:
		rd := en.cfg.Model.Reads[s.op]
		want, ok := state[keyOf(got[model.ModelKey])]
		switch {
		case ok:
		case en.cfg.Model.HasStates():
			want = en.cfg.Model.Start
		default:
			if err := rd.Absent.Decode(&want); err != nil {
				return fmt.Errorf("model.reads.%s.absent: %v", s.op, err)
			}
		}
		e, err := expectOn(st.Expect, rd.Fact, want)
		if err != nil {
			return fmt.Errorf("step %s: %w", st.ID, err)
		}
		st.Expect = e
	}
	return nil
}

func keyOf(v any) string {
	return fmt.Sprintf("%T:%v", v, v)
}

func expectOn(e *model.Expect, fact string, want any) (*model.Expect, error) {
	path, ok := expr.Canonical(fact)
	if !ok {
		return nil, fmt.Errorf("model fact %s isn't a path", fact)
	}
	same := func(p string) bool {
		c, ok := expr.Canonical(p)
		return ok && c == path
	}
	out := model.Expect{}
	if e != nil {
		out = *e
	}
	out.Equal = withoutKey(out.Equal, same)
	out.Length = withoutKey(out.Length, same)
	out.Contains = withoutKey(out.Contains, same)
	out.Matches = withoutKey(out.Matches, same)
	out.Excludes = withoutKey(out.Excludes, same)
	out.Differs = withoutKey(out.Differs, same)
	out.AtLeast = withoutKey(out.AtLeast, same)
	out.AtMost = withoutKey(out.AtMost, same)
	out.Keys = withoutKey(out.Keys, same)
	out.Unordered = withoutKey(out.Unordered, same)
	out.Any = withoutKey(out.Any, same)
	out.None = withoutKey(out.None, same)
	out.Counts = withoutKey(out.Counts, same)
	out.Present = slices.DeleteFunc(slices.Clone(out.Present), same)
	out.Absent = slices.DeleteFunc(slices.Clone(out.Absent), same)
	if out.Equal == nil {
		out.Equal = map[string]any{}
	}
	out.Equal[fact] = want
	return &out, nil
}

func withoutKey[V any](m map[string]V, drop func(string) bool) map[string]V {
	if m == nil {
		return nil
	}
	out := maps.Clone(m)
	maps.DeleteFunc(out, func(k string, _ V) bool { return drop(k) })
	if len(out) == 0 {
		return nil
	}
	return out
}
