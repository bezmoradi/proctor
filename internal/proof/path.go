package proof

import (
	"maps"
	"slices"
	"strings"
)

func (s scope) settled(t Term) Term {
	if name, root, ok := t.path(); ok && len(t.Args) > 0 && s.has(name) && !s.hides(root) {
		return Term{Name: name, Text: t.Text, Column: t.Column}
	}
	t.Args = slices.Clone(t.Args)
	rest := t.Args
	if (t.Op == "every" || t.Op == "some") && len(t.Args) > 0 {
		inner, last := s, len(t.Args)-1
		inner.names = maps.Clone(s.names)
		if inner.names == nil {
			inner.names = map[string]bound{}
		}
		inner.names[t.Args[0].Name] = bound{}
		t.Args[last], rest = inner.settled(t.Args[last]), t.Args[1:last]
	}
	for i, a := range rest {
		rest[i] = s.settled(a)
	}
	return t
}

func holderOf(name string) string {
	if end := strings.IndexAny(name, ".["); end >= 0 {
		return name[:end]
	}
	return name
}

func (s scope) hides(name string) bool {
	_, hidden := s.names[name]
	return hidden
}

func (s scope) has(name string) bool {
	if _, listed := s.list(name); listed {
		return true
	}
	return slices.ContainsFunc(s.known, func(v Variable) bool {
		_, _, part := s.listOf(v.Name)
		return !part && v.answersTo(name)
	})
}

func (t Term) path() (name, root string, ok bool) {
	if t.Name != "" {
		return t.Name, holderOf(t.Name), true
	}
	if t.Op != "index" && t.Op != "field" || len(t.Args) != 2 {
		return "", "", false
	}
	of, root, ok := t.Args[0].path()
	part := "." + strings.TrimPrefix(t.Args[1].Name, ".")
	if t.Op == "index" {
		if t.Args[1].Number == nil {
			return "", "", false
		}
		part = "[" + t.Args[1].Number.String() + "]"
	}
	if within, called := strings.CutSuffix(of, ")"); called {
		return within + part + ")", root, ok
	}
	return of + part, root, ok
}
