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
			t.takenLists = append(t.takenLists, takenList{lists[i].Name, f.item})
		}
	}
}

func (t *translator) overwritesItem(m *memory, field string, of types.Type, at token.Pos) error {
	if !slices.ContainsFunc(t.takenLists, func(l takenList) bool { return t.memories[itemKey(l.item)] == m }) {
		return nil
	}
	if err := t.overwrites(of, at); err != nil {
		return err
	}
	for _, l := range t.takenLists {
		if t.memories[itemKey(l.item)] == m {
			t.setsUnread(l.name+"[i]"+field, of)
		}
	}
	return nil
}

func (t *translator) setsUnread(name string, of types.Type) {
	l := t.src.layoutOf(of)
	if !l.known {
		t.sets[name] = true
	}
	for _, h := range l.hidden {
		if !h.blank {
			t.sets[name+h.name] = true
		}
	}
}

func (t *translator) overwrites(of types.Type, at token.Pos) error {
	for _, l := range t.takenLists {
		if fields := arrayOf(l.item, of); fields != nil {
			return t.unsupported(fmt.Sprintf("a write of a whole %s, whose array %s the list %s can be a part of,", t.src.typeName(of), strings.Join(fields, "."), l.name), at)
		}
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
