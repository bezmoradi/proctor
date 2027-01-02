package golang

import (
	"fmt"
	"go/token"
	"go/types"
	"slices"
	"strings"

	"proctor/internal/proof"
)

type takenList struct {
	name string
	item types.Type
}

func (t *translator) takes(l layout, lists []proof.List) {
	for i, f := range l.lists {
		if !f.isText() {
			t.takesList(lists[i].Name, f.item)
		}
	}
}

func (t *translator) takesList(name string, item types.Type) {
	t.takenLists = append(t.takenLists, takenList{name, item})
	for _, f := range t.src.layoutOf(item).lists {
		if !f.isText() {
			t.takesList(name+"[i]"+f.names[0], f.item)
		}
	}
}

func (t *translator) overwritesItem(s *spot, at token.Pos) error {
	if !slices.ContainsFunc(t.takenLists, func(l takenList) bool { return t.memories[itemKey(l.item)] == s.memory }) {
		return nil
	}
	if err := t.overwrites(s.array, s.of, at); err != nil {
		return err
	}
	if err := t.overwritesArray(s.memory.of, at); err != nil {
		return err
	}
	for _, l := range t.takenLists {
		if t.memories[itemKey(l.item)] == s.memory {
			t.setsUnread(l.name+"[i]"+s.field, s.of)
		}
	}
	return nil
}

func (t *translator) overwritesArray(item types.Type, at token.Pos) error {
	holders := slices.Clone(t.takenLists)
	if t.given != nil {
		holders = append(holders, takenList{t.given.name, t.given.at.of})
	}
	for _, h := range holders {
		if fields := arrayOf(item, h.item); fields != nil {
			return t.unsupported(fmt.Sprintf("a write of an item of type %s, which can be a part of the array %s in %s,", t.src.typeName(item), t.arrayName(h.item, fields), h.name), at)
		}
	}
	return nil
}

func (t *translator) arrayName(of types.Type, fields []string) string {
	if len(fields) == 0 {
		return "of type " + t.src.typeName(of)
	}
	return strings.Join(fields, ".")
}

func (t *translator) setsUnread(name string, of types.Type) {
	l := t.src.layoutOf(of)
	if !l.known {
		t.sets[name] = true
	}
	for _, h := range l.hidden {
		if !h.blank {
			t.sets[name+h.names[0]] = true
		}
	}
}

func (t *translator) overwrites(array, of types.Type, at token.Pos) error {
	within, what := outermost(array, of), "a write of a whole "
	if array != nil {
		what = "a write inside a "
	}
	for _, l := range t.takenLists {
		fields := arrayOf(l.item, within)
		if fields == nil {
			continue
		}
		which := "which"
		if len(fields) > 0 {
			which = "whose array " + strings.Join(fields, ".")
		}
		return t.unsupported(fmt.Sprintf("%s%s, %s the list %s can be a part of,", what, t.src.typeName(within), which, l.name), at)
	}
	return nil
}

func arrayOf(item, within types.Type) []string {
	switch u := within.Underlying().(type) {
	case *types.Struct:
		for f := range u.Fields() {
			if f.Name() == "_" {
				continue
			}
			if inner := arrayOf(item, f.Type()); inner != nil {
				return append([]string{f.Name()}, inner...)
			}
		}
	case *types.Array:
		if types.IdenticalIgnoreTags(u.Elem(), item) {
			return []string{}
		}
		return arrayOf(item, u.Elem())
	}
	return nil
}
