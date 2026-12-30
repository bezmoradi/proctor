package golang

import (
	"go/types"
	"slices"
	"strings"

	"proctor/internal/proof"
)

const mostLeaves = 256

var errorType = types.Universe.Lookup("error").Type()

type leafKind string

const (
	plainLeaf    leafKind = ""
	errorLeaf    leafKind = "error"
	startLeaf    leafKind = "start"
	lengthLeaf   leafKind = "length"
	capacityLeaf leafKind = "capacity"
	listLeaf     leafKind = "list"
	bytesLeaf    leafKind = "bytes"
)

type leaf struct {
	path  []int
	names []string
	of    proof.Type
	kind  leafKind
}

func (l leaf) nilable() bool { return l.kind == errorLeaf || l.kind == listLeaf }

func (k leafKind) part(name string) string {
	switch k {
	case startLeaf:
		return "start of " + name
	case lengthLeaf:
		return "len(" + name + ")"
	case capacityLeaf:
		return "cap(" + name + ")"
	}
	return name
}

type hiddenField struct {
	name  string
	of    types.Type
	blank bool
}

type span struct{ from, to int }

type layout struct {
	known  bool
	leaves []leaf
	lists  []listField
	hidden []hiddenField
	fields []span
}

func isError(t types.Type) bool { return types.Identical(t, errorType) }

func isText(t types.Type) bool {
	b, ok := t.Underlying().(*types.Basic)
	return ok && b.Info()&types.IsString != 0
}

func pointedStruct(t types.Type) (types.Type, bool) {
	p, ok := t.Underlying().(*types.Pointer)
	if !ok {
		return nil, false
	}
	_, ok = p.Elem().Underlying().(*types.Struct)
	return p.Elem(), ok
}

func (s *source) layoutOf(t types.Type) layout {
	if l, done := s.layouts[t]; done {
		return l
	}
	l := s.newLayout(t)
	s.layouts[t] = l
	return l
}

func (s *source) newLayout(t types.Type) layout {
	if scalar, ok := typeOf(t); ok {
		return layout{known: true, leaves: []leaf{{names: []string{""}, of: scalar}}}
	}
	if isError(t) {
		return layout{known: true, leaves: []leaf{{names: []string{""}, of: proof.Bool, kind: errorLeaf}}}
	}
	if isText(t) {
		return layout{known: true, leaves: textLeaves, lists: []listField{{names: []string{""}}}}
	}
	if list, ok := t.Underlying().(*types.Slice); ok && s.fitsList(list.Elem()) {
		return layout{known: true, leaves: listLeaves, lists: []listField{{names: []string{""}, item: list.Elem()}}}
	}
	fields, ok := t.Underlying().(*types.Struct)
	if !ok {
		return layout{}
	}
	out := layout{known: true}
	for i := range fields.NumFields() {
		f, from := fields.Field(i), len(out.leaves)
		if inner := s.layoutOf(f.Type()); inner.known && s.reaches(f) {
			for _, l := range inner.leaves {
				l.path = append([]int{i}, l.path...)
				l.names = s.fieldNames(t, f, i, l.names)
				out.leaves = append(out.leaves, l)
			}
			for _, list := range inner.lists {
				list.first += from
				list.path = append([]int{i}, list.path...)
				list.names = s.fieldNames(t, f, i, list.names)
				out.lists = append(out.lists, list)
			}
			for _, h := range inner.hidden {
				h.name = "." + f.Name() + h.name
				out.hidden = append(out.hidden, h)
			}
		} else {
			out.hidden = append(out.hidden, hiddenField{"." + f.Name(), f.Type(), f.Name() == "_"})
		}
		out.fields = append(out.fields, span{from, len(out.leaves)})
		if len(out.leaves) > mostLeaves {
			return layout{}
		}
	}
	return out
}

func (s *source) reaches(f *types.Var) bool {
	return f.Name() != "_" && (f.Exported() || s.inModule(f.Pkg().Path()))
}

func (s *source) fieldNames(t types.Type, f *types.Var, i int, inner []string) []string {
	var out []string
	for _, name := range inner {
		out = append(out, "."+f.Name()+name)
	}
	if !f.Embedded() {
		return out
	}
	for _, name := range inner {
		first, _, _ := strings.Cut(strings.TrimPrefix(name, "."), ".")
		if first == "" {
			continue
		}
		o, index, _ := types.LookupFieldOrMethod(t, true, s.types, first)
		if _, field := o.(*types.Var); field && index[0] == i {
			out = append(out, name)
		}
	}
	return out
}

type naming func(field string) string

func called(base string) naming { return func(field string) string { return base + field } }

func calledAfter(base string) naming {
	return func(field string) string { return afterName(base + field) }
}

func (n naming) all(fields []string) []string {
	out := make([]string, len(fields))
	for i, field := range fields {
		out[i] = n(field)
	}
	return out
}

func (l layout) variables(name naming) []proof.Variable {
	out := make([]proof.Variable, len(l.leaves))
	for i, leaf := range l.leaves {
		names := name.all(leaf.names)
		for k := range names {
			names[k] = leaf.kind.part(names[k])
		}
		out[i] = proof.Variable{Name: names[0], Type: leaf.of, Nilable: leaf.nilable(), Aliases: names[1:]}
	}
	return out
}

func (l layout) unread(s *source, name naming) []proof.Unread {
	var out []proof.Unread
	for _, h := range l.hidden {
		if !h.blank {
			out = append(out, proof.Unread{Name: name(h.name), Is: unreadType(s, h.of)})
		}
	}
	if len(l.fields) > 0 {
		out = append(out, proof.Unread{Name: name(""), Is: "a struct, and a rule reads its fields, such as " + l.example(name)})
	}
	return out
}

func (l layout) hides(s *source, name string) []string {
	var out []string
	for _, h := range l.hidden {
		if !h.blank {
			out = append(out, name+h.name)
		}
	}
	for _, list := range l.lists {
		if !list.isText() {
			out = append(out, s.layoutOf(list.item).hides(s, name+list.names[0]+"[i]")...)
		}
	}
	return out
}

func (l layout) example(name naming) string {
	if len(l.leaves) == 0 {
		return name(".field")
	}
	return name(l.leaves[0].names[0])
}

func unreadType(s *source, t types.Type) string {
	return "a value of type " + s.typeName(t) + ", which a rule can't read yet"
}

func (l layout) comparable() bool {
	return !slices.ContainsFunc(l.hidden, func(h hiddenField) bool { return !h.blank }) &&
		!slices.ContainsFunc(l.leaves, leaf.nilable)
}

func (l layout) sameShape(other layout) bool {
	return l.known && other.known && slices.EqualFunc(l.leaves, other.leaves, func(a, b leaf) bool {
		return a.of == b.of && a.kind == b.kind
	})
}
