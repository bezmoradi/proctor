package proof

import (
	"math/big"
	"slices"
	"strings"
)

const (
	farthest  = 1 << 55
	mostItems = 1 << 48
)

var address = Type{Bits: 64, Signed: true}

func numberOf(n int64) Expr { return Const(address, big.NewInt(n)) }

func (t Type) item() Type { return Type{Bits: t.Bits, Signed: t.Signed} }

func (l List) isText() bool { return l.Capacity == "" }

func itemAt(memory, start, i Expr) Expr {
	return Apply(OpItem, memory.Type.item(), memory, Apply(OpAdd, address, start, i))
}

func number64(name string) Expr { return Read(Variable{Name: name, Type: address}) }

func (l List) sharesMemory(o List) bool {
	return slices.ContainsFunc(l.Items, func(i Item) bool {
		return slices.ContainsFunc(o.Items, func(j Item) bool { return i.Memory == j.Memory })
	})
}

func (f Function) alone(l List) bool {
	return !f.sharedInside(l) && !slices.ContainsFunc(f.slots(), func(o List) bool { return o.Start != l.Start && o.sharesMemory(l) })
}

func (f Function) sharedInside(l List) bool {
	return slices.ContainsFunc(f.heldItems(), func(i Item) bool { return i.isList() && List{Items: i.Items}.sharesMemory(l) })
}

func (f Function) slots() []List {
	var out []List
	for _, l := range f.Given {
		if !slices.ContainsFunc(out, func(o List) bool { return o.Start == l.Start }) {
			out = append(out, l)
		}
	}
	return out
}

func (f Function) facts() []Expr {
	var out []Expr
	if f.Free.Name != "" {
		out = append(out, Apply(OpLe, Bool, numberOf(0), Read(f.Free)), Apply(OpLe, Bool, Read(f.Free), numberOf(farthest)))
	}
	for _, l := range f.slots() {
		out = append(out, l.facts(f.Free)...)
	}
	return out
}

func (i Item) readAt(at Expr) []Expr {
	out := make([]Expr, len(i.parts()))
	for k, memory := range i.parts() {
		of := address
		if k == 3 {
			of = Bool
		}
		out[k] = Apply(OpItem, of, Read(Variable{Name: memory, Type: Type{Bits: of.Bits, Signed: of.Signed, Memory: true}}), at)
	}
	return out
}

func (i Item) fits(at Expr, free Variable) Expr {
	parts := i.readAt(at)
	if i.isText() {
		return within(parts[0], parts[1], free)
	}
	start, length, room, set := parts[0], parts[1], parts[2], parts[3]
	isNil := Both(Apply(OpEq, Bool, start, numberOf(0)), Apply(OpEq, Bool, room, numberOf(0)))
	sizes := Both(Apply(OpLe, Bool, numberOf(0), length), Both(Apply(OpLe, Bool, length, room), Apply(OpLe, Bool, room, numberOf(i.Most))))
	return Both(Either(set, isNil), Both(sizes, within(start, room, free)))
}

func (i Item) keptAt(at Expr, free Variable) Expr {
	fits := i.fits(at, free)
	if i.isText() {
		parts := i.readAt(at)
		return Either(fits, isConstantText(parts[0], parts[1]))
	}
	return fits
}

func within(start, length Expr, free Variable) Expr {
	atMost := func(a, b Expr) Expr { return Apply(OpLe, Bool, a, b) }
	return Both(Both(atMost(numberOf(0), start), atMost(numberOf(0), length)), Both(atMost(length, Read(free)), atMost(start, Apply(OpSub, address, Read(free), length))))
}

func isConstantText(start, length Expr) Expr {
	return Both(Apply(OpLt, Bool, start, numberOf(0)), Both(Apply(OpLe, Bool, numberOf(0), length), Apply(OpLe, Bool, start, Apply(OpNeg, address, length))))
}

func (f Function) heldFacts(cells int64) []Expr {
	var out []Expr
	for _, i := range f.heldItems() {
		at := number64("an item of " + i.Memory)
		end := Read(f.Free)
		if cells > 0 {
			end = numberOf(cells)
		}
		out = append(out, Apply(OpEvery, Bool, at, numberOf(0), end, i.fits(at, f.Free)))
	}
	return out
}

func (l List) facts(free Variable) []Expr {
	var out []Expr
	atMost := func(a, b Expr) { out = append(out, Apply(OpLe, Bool, a, b)) }
	zero, start, length := numberOf(0), number64(l.Start), number64(l.Length)
	room := length
	if !l.isText() {
		room = number64(l.Capacity)
		atMost(length, room)
		out = append(out, Either(Read(Variable{Name: l.Set}), Both(Apply(OpEq, Bool, start, zero), Apply(OpEq, Bool, room, zero))))
	}
	atMost(zero, start)
	atMost(zero, length)
	atMost(room, numberOf(l.Most))
	atMost(start, Apply(OpSub, address, Read(free), room))
	return out
}

const atTheEnd = "end of "

func (l List) ended() List {
	items := slices.Clone(l.Items)
	for i := range items {
		items[i] = items[i].renamed(func(name string) string { return atTheEnd + name })
	}
	l.Items = items
	return l
}

func (i Item) renamed(by func(string) string) Item {
	i.Memory = by(i.Memory)
	switch {
	case i.isText():
		i.Length, i.Text = by(i.Length), by(i.Text)
	case i.isList():
		i.Length, i.Capacity, i.Set = by(i.Length), by(i.Capacity), by(i.Set)
		i.Items = slices.Clone(i.Items)
		for k := range i.Items {
			i.Items[k] = i.Items[k].renamed(by)
		}
	}
	return i
}

func memoryName(name string) string {
	if inner, ok := strings.CutPrefix(name, beforeCall); ok {
		name = strings.TrimSuffix(inner, ")")
	}
	return strings.TrimPrefix(name, atTheEnd)
}

func endedMemory(m Variable) Variable {
	m.Name = atTheEnd + m.Name
	return m
}

func (f Function) before() scope {
	return scope{known: f.Params, unread: f.Unread, lists: f.Given, memories: f.Memories}
}

func (f Function) afterwards() scope {
	out := scope{known: f.outcomes(), unread: f.Unread, lists: slices.Clone(f.Given), memories: slices.Clone(f.Memories)}
	for _, l := range f.Returned {
		out.lists = append(out.lists, l.ended())
	}
	for _, m := range f.Memories {
		out.memories = append(out.memories, endedMemory(m))
	}
	return out
}

func (f Function) free() Function {
	out := Function{Params: f.outcomes(), Unread: f.Unread, Memories: slices.Clone(f.Memories), Free: f.Free, Given: slices.Clone(f.Given)}
	for _, l := range f.Returned {
		out.Given = append(out.Given, l.ended())
	}
	for _, m := range f.Memories {
		out.Memories = append(out.Memories, endedMemory(m))
	}
	return out
}

func (i Item) isField(path string) bool { return i.Name == path || slices.Contains(i.Aliases, path) }

func (i Item) partOf(path string) (part string, inside bool) {
	return fieldOf(append([]string{i.Name}, i.Aliases...), path)
}

func (i Item) isWithin(path string) bool {
	_, inside := i.partOf(path)
	return inside
}

func fieldOf(names []string, path string) (field string, found bool) {
	for _, name := range names {
		rest, inside := strings.CutPrefix(name, path)
		if !inside || rest == "" || rest[0] != '.' && rest[0] != '[' {
			continue
		}
		if rest = strings.TrimPrefix(rest, "."); len(rest) > len(field) {
			field, found = rest, true
		}
	}
	return field, found
}
