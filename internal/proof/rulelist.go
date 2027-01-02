package proof

import (
	"fmt"
	"math/big"
	"slices"
	"strings"
)

type listView struct {
	start, length, room, set Expr
	text, held               bool
	items                    []Item
	memories                 []Variable
	inner                    []innerView
	bytes                    []*big.Int
	unread                   []string
}

type innerView struct {
	length, room, set Variable
	of                *listView
}

type itemView struct {
	list *listView
	at   Expr
	path string
}

func (b bound) isList() bool { return b.list != nil }

func (s scope) behind(op string, left Expr) scope {
	switch op {
	case "&&":
		s.guards = append(slices.Clip(s.guards), left)
	case "||":
		s.guards = append(slices.Clip(s.guards), Not(left))
	}
	return s
}

func (s scope) list(name string) (List, bool) {
	for _, l := range s.lists {
		if !l.Unnamed && (l.Name == name || slices.Contains(l.Aliases, name)) {
			return l, true
		}
	}
	return List{}, false
}

func (s scope) listOf(part string) (l List, first, isPart bool) {
	for _, l := range s.lists {
		if part == l.Start || part == l.Length || part == l.Capacity || part == l.Set {
			return l, part == l.Start, true
		}
	}
	return List{}, false, false
}

func (s scope) view(l List) (bound, error) {
	ruled := func(part string, t Type) Expr { return s.ruled(Variable{Name: part, Type: t}, l.Within) }
	v, err := s.itemsOf(l.Name, l.Items, l.Unread)
	if err != nil {
		return bound{}, err
	}
	v.start, v.length, v.text = number64(l.Start), ruled(l.Length, address), l.isText()
	v.room = v.length
	if v.text {
		return bound{list: v}, nil
	}
	v.room, v.set = ruled(l.Capacity, address), ruled(l.Set, Bool)
	return bound{expr: v.set, orNull: true, list: v}, nil
}

func (s scope) itemsOf(name string, items []Item, unread []string) (*listView, error) {
	v := &listView{items: items, unread: unread}
	memory := func(name string) (Variable, bool) {
		at := slices.IndexFunc(s.memories, func(m Variable) bool { return m.Name == name })
		if at < 0 {
			return Variable{}, false
		}
		return s.memories[at], true
	}
	for _, i := range items {
		var parts []Variable
		for _, part := range i.parts() {
			m, found := memory(part)
			if !found {
				return nil, fmt.Errorf("the translated function has no memory for the items of %s", name)
			}
			parts = append(parts, m)
		}
		var inner innerView
		switch {
		case i.isText():
			bytes, found := memory(i.Text)
			if !found {
				return nil, fmt.Errorf("the translated function has no memory for the texts in %s", name)
			}
			inner = innerView{length: parts[1], of: &listView{text: true, items: []Item{{Memory: i.Text}}, memories: []Variable{bytes}, inner: []innerView{{}}}}
		case i.isList():
			of, err := s.itemsOf(name+"[i]"+i.Name, i.Items, i.Unread)
			if err != nil {
				return nil, err
			}
			inner = innerView{length: parts[1], room: parts[2], set: parts[3], of: of}
		}
		v.memories, v.inner = append(v.memories, parts[0]), append(v.inner, inner)
	}
	return v, nil
}

func (s scope) read(t Term, inside Expr) {
	s.met.accesses = append(s.met.accesses, access{t.Text, misuse{list: t.Args[0].Text}, s.guards, s.bound, Not(inside)})
}

func (s scope) fresh(name string, t Type) Variable {
	s.met.bound++
	return Variable{Name: fmt.Sprintf("%s in %s, %d", name, s.where, s.met.bound), Type: t}
}

func bindList(t Term, names scope) (b bound, bindsItself bool, err error) {
	switch t.Op {
	case "text":
		v := &listView{text: true, bytes: make([]*big.Int, len(t.Args)), items: []Item{{}}}
		for i, a := range t.Args {
			if a.Number == nil {
				return bound{}, true, at(t, "the text holds something that isn't a byte")
			}
			v.bytes[i] = a.Number
		}
		v.start, v.length = numberOf(0), numberOf(int64(len(v.bytes)))
		v.room = v.length
		return bound{list: v}, true, nil
	case "field":
		b, err := bindField(t, names)
		return b, true, err
	case "every", "some":
		b, err := bindEvery(t, names)
		return b, true, err
	}
	return bound{}, false, nil
}

func bindEvery(t Term, names scope) (bound, error) {
	if len(t.Args) != 4 || t.Args[0].Name == "" {
		return bound{}, at(t, "%s takes a name, where it starts, where it ends, and a rule", t.Op)
	}
	var ends [2]bound
	for i := range ends {
		b, err := bind(t.Args[i+1], names)
		if err != nil {
			return bound{}, err
		}
		if b.kind() != numberKind {
			return bound{}, at(t.Args[i+1], "%s goes from a number to a number, but %s is %s", t.Op, t.Args[i+1].Text, b.kind())
		}
		ends[i] = b
	}
	wide := Type{Bits: max(address.Bits, ends[0].expr.Type.Bits, ends[1].expr.Type.Bits), Signed: true}
	from, to := widen(ends[0].expr, wide), widen(ends[1].expr, wide)
	least, most := Limits(address)
	if wide != address && ends[0].lo.Cmp(least) >= 0 && ends[1].lo.Cmp(least) >= 0 && ends[1].hi.Cmp(most) <= 0 {
		isInside := Apply(OpLe, Bool, from, to)
		to = widen(to, address)
		from, wide = Apply(OpChoose, address, isInside, widen(from, address), to), address
	}
	name := t.Args[0].Name
	v := names.fresh(name, wide)
	lo, hi := ends[0].lo, plus(ends[1].hi, -1)
	if hi.Cmp(lo) < 0 {
		hi = lo
	}
	inner := names
	inner.names = map[string]bound{name: {expr: Read(v), lo: lo, hi: hi}}
	for k, b := range names.names {
		if k != name {
			inner.names[k] = b
		}
	}
	inner.bound = append(slices.Clip(names.bound), v)
	inner.guards = append(slices.Clip(names.guards), Apply(OpLe, Bool, from, Read(v)), Apply(OpLt, Bool, Read(v), to))
	rule, err := bind(t.Args[3], inner)
	switch {
	case err != nil:
		return bound{}, err
	case rule.kind() != truthKind:
		return bound{}, at(t.Args[3], "%s takes a rule that is true or false, but %s is %s", t.Op, t.Args[3].Text, rule.kind())
	case t.Op == "some":
		return bound{expr: Not(Apply(OpEvery, Bool, Read(v), from, to, Not(rule.expr)))}, nil
	}
	return bound{expr: Apply(OpEvery, Bool, Read(v), from, to, rule.expr)}, nil
}

func bindField(t Term, names scope) (bound, error) {
	if len(t.Args) != 2 || t.Args[1].Name == "" {
		return bound{}, at(t, "a field needs an item and a name")
	}
	b, err := bind(t.Args[0], names)
	if err != nil {
		return bound{}, err
	}
	if b.item == nil {
		return bound{}, at(t, "%s is %s, which has no fields a rule can read", t.Args[0].Text, b.kind())
	}
	path := b.item.path + "." + strings.TrimPrefix(t.Args[1].Name, ".")
	return b.item.list.item(t, b.item.at, path)
}

func (v itemView) indexed(t Term) (bound, error) {
	isArray := slices.ContainsFunc(v.list.items, func(i Item) bool { return i.isWithin(v.path+"[0]") || i.isField(v.path+"[0]") })
	if !isArray {
		return bound{}, at(t, "%s is %s, which has no item to read by a number", t.Args[0].Text, itemKind)
	}
	if t.Args[1].Number == nil {
		return bound{}, at(t, "%s is an array, and a rule reads its items with a whole number, such as %s[0]", t.Args[0].Text, t.Args[0].Text)
	}
	return v.list.item(t, v.at, v.path+"["+t.Args[1].Number.String()+"]")
}

func (v *listView) item(t Term, i Expr, path string) (bound, error) {
	for k, item := range v.items {
		if item.isField(path) {
			if !item.isPlain() {
				return v.heldAt(k, i), nil
			}
			return scalar(t, v.leaf(k, i))
		}
	}
	if path == "" || slices.ContainsFunc(v.items, func(item Item) bool { return item.isWithin(path) }) {
		return bound{item: &itemView{v, i, path}}, nil
	}
	var known []string
	for _, item := range v.items {
		known = append(known, strings.TrimPrefix(item.Name, "."))
	}
	return bound{}, at(t, "the items have no field %s that a rule can read; the fields are %s", strings.TrimPrefix(path, "."), strings.Join(known, ", "))
}

func (v *listView) heldAt(k int, i Expr) bound {
	inner := v.inner[k]
	out := *inner.of
	out.start, out.length, out.held = v.leaf(k, i), itemAt(Read(inner.length), v.start, i), true
	out.room = out.length
	if out.text {
		return bound{list: &out}
	}
	out.room, out.set = itemAt(Read(inner.room), v.start, i), itemAt(Read(inner.set), v.start, i)
	return bound{expr: out.set, orNull: true, list: &out}
}

func scalar(t Term, e Expr) (bound, error) {
	if e.Type.IsBool() {
		return bound{expr: e}, nil
	}
	lo, hi := Limits(e.Type)
	return number(t, lo, hi, func(w Type) Expr { return widen(e, w) })
}

func (v *listView) leaf(k int, i Expr) Expr {
	if v.memories != nil {
		return itemAt(Read(v.memories[k]), v.start, i)
	}
	at, of := Apply(OpAdd, address, v.start, i), Type{Bits: 8}
	out := Const(of, new(big.Int))
	for n, b := range v.bytes {
		out = Apply(OpChoose, of, Apply(OpEq, Bool, at, numberOf(int64(n))), Const(of, b), out)
	}
	return out
}

func (v *listView) itemType(k int) Type {
	if v.memories == nil {
		return Type{Bits: 8}
	}
	return v.memories[k].Type.item()
}

func (v *listView) isPlain() bool {
	return len(v.items) == 1 && v.items[0].Name == "" && v.items[0].isPlain()
}

func bindOnLists(t Term, args []bound, names scope) (bound, error) {
	if t.Op == "index" && len(args) == 2 && args[0].item != nil {
		return args[0].item.indexed(t)
	}
	lists := map[string]int{"sameItems": 2, "apart": 2}
	count := max(lists[t.Op], 1)
	wanted := map[string]int{"len": 1, "sorted": 1, "index": 2, "count": 2, "sameItems": 2, "apart": 2, "slice": 3}[t.Op]
	if len(args) != wanted {
		return bound{}, at(t, "%s takes %d values, not %d", t.Op, wanted, len(args))
	}
	for i, a := range args {
		if i < count && !a.isList() {
			return bound{}, at(t.Args[i], "%s takes a list or a text, but %s is %s", t.Text, t.Args[i].Text, a.kind())
		}
	}
	x := args[0].list
	switch t.Op {
	case "len":
		return bound{expr: x.length, lo: new(big.Int), hi: big.NewInt(mostItems)}, nil
	case "index":
		return bindIndex(t, args, names)
	case "slice":
		return bindSlice(t, args, names)
	case "apart":
		return bindApart(t, args)
	}
	if !x.isPlain() {
		return bound{}, at(t, "%s takes a list whose items are numbers, characters or true and false; compare the items, or their fields, with every", t.Op)
	}
	switch t.Op {
	case "count":
		return bindCount(t, x, args[1])
	case "sorted":
		return bindSorted(t, x, names)
	}
	y := args[1].list
	if !y.isPlain() || x.itemType(0) != y.itemType(0) || x.memories == nil || y.memories == nil {
		return bound{}, at(t, "sameItems takes two lists of the same kind")
	}
	v := names.fresh("a value", x.itemType(0))
	same := Apply(OpEvery, Bool, Read(v), Apply(OpEq, Bool, x.count(Read(v)), y.count(Read(v))))
	return bound{expr: Both(Apply(OpEq, Bool, x.length, y.length), same)}, nil
}

func (v *listView) count(item Expr) Expr {
	return Apply(OpCount, address, Read(v.memories[0]), v.start, v.length, item)
}

func bindCount(t Term, x *listView, b bound) (bound, error) {
	of := x.itemType(0)
	switch {
	case x.memories == nil:
		return bound{}, at(t, "count takes a list or a text of the function")
	case of.IsBool() && b.kind() != truthKind || !of.IsBool() && b.kind() != numberKind:
		return bound{}, at(t, "count compares the items with %s, which is %s", t.Args[1].Text, b.kind())
	}
	most := big.NewInt(mostItems)
	if of.IsBool() {
		return bound{expr: x.count(b.expr), lo: new(big.Int), hi: most}, nil
	}
	lo, hi := Limits(of)
	wide := Type{Bits: max(signedBits(lo), signedBits(hi), b.expr.Type.Bits), Signed: true}
	v := widen(b.expr, wide)
	fits := Both(Apply(OpLe, Bool, Const(wide, lo), v), Apply(OpLe, Bool, v, Const(wide, hi)))
	return bound{expr: Apply(OpChoose, address, fits, x.count(widen(b.expr, of)), numberOf(0)), lo: new(big.Int), hi: most}, nil
}

func bindSorted(t Term, x *listView, names scope) (bound, error) {
	if x.itemType(0).IsBool() {
		return bound{}, at(t, "sorted takes a list of numbers")
	}
	early, late := names.fresh("earlier", address), names.fresh("later", address)
	rises := Apply(OpLe, Bool, x.leaf(0, Read(early)), x.leaf(0, Read(late)))
	return bound{expr: Apply(OpEvery, Bool, Read(late), numberOf(0), x.length, Apply(OpEvery, Bool, Read(early), numberOf(0), Read(late), rises))}, nil
}

func bindIndex(t Term, args []bound, names scope) (bound, error) {
	if args[1].kind() != numberKind {
		return bound{}, at(t.Args[1], "an index is a number, but %s is %s", t.Args[1].Text, args[1].kind())
	}
	x, i := args[0].list, args[1].expr
	wide := Type{Bits: max(address.Bits, i.Type.Bits), Signed: true}
	names.read(t, Both(Apply(OpLe, Bool, Const(wide, new(big.Int)), widen(i, wide)), Apply(OpLt, Bool, widen(i, wide), widen(x.length, wide))))
	return x.item(t, widen(i, address), "")
}

func bindSlice(t Term, args []bound, names scope) (bound, error) {
	wide := Type{Bits: address.Bits, Signed: true}
	for i, a := range args[1:] {
		if a.kind() != numberKind {
			return bound{}, at(t.Args[i+1], "a slice goes from a number to a number, but %s is %s", t.Args[i+1].Text, a.kind())
		}
		wide.Bits = max(wide.Bits, a.expr.Type.Bits)
	}
	x, from, to := *args[0].list, args[1].expr, args[2].expr
	inside := Both(Apply(OpLe, Bool, Const(wide, new(big.Int)), widen(from, wide)),
		Both(Apply(OpLe, Bool, widen(from, wide), widen(to, wide)), Apply(OpLe, Bool, widen(to, wide), widen(x.length, wide))))
	names.read(t, inside)
	from, to = widen(from, address), widen(to, address)
	x.start, x.length = Apply(OpAdd, address, x.start, from), Apply(OpSub, address, to, from)
	x.room = x.length
	return bound{list: &x}, nil
}

func bindApart(t Term, args []bound) (bound, error) {
	x, y := args[0].list, args[1].list
	if x.text || y.text {
		return bound{}, at(t, "apart takes two lists; a text never changes, so sharing it means nothing")
	}
	if x.held || y.held {
		return bound{}, at(t, "apart takes two lists that are a parameter, a result or a field of one, not a list that an item holds")
	}
	if !slices.EqualFunc(x.memories, y.memories, func(a, b Variable) bool { return memoryName(a.Name) == memoryName(b.Name) }) {
		return bound{}, at(t, "apart takes two lists whose items have the same type")
	}
	zero := numberOf(0)
	behind := func(a, b *listView) Expr { return Apply(OpLe, Bool, Apply(OpAdd, address, a.start, a.room), b.start) }
	empty := Either(Apply(OpEq, Bool, x.room, zero), Apply(OpEq, Bool, y.room, zero))
	return bound{expr: Either(empty, Either(behind(x, y), behind(y, x)))}, nil
}

func compareLists(t Term, a, b bound, names scope) (bound, error) {
	kinds := []string{a.kind(), b.kind()}
	equality := t.Op == "==" || t.Op == "!="
	var same Expr
	switch {
	case equality && slices.Contains(kinds, listKind) && slices.Contains(kinds, nilKind):
		same = Apply(OpEq, Bool, a.expr, b.expr)
	case equality && kinds[0] == textKind && kinds[1] == textKind:
		same = sameText(a.list, b.list, names)
	default:
		return bound{}, at(t, "%s compares %s with %s, and a rule compares a list only with nil and a text only with a text, by == or !=; compare items with every", t.Op, kinds[0], kinds[1])
	}
	if t.Op == "!=" {
		same = Not(same)
	}
	return bound{expr: same}, nil
}

type itemPart struct {
	at   int
	name string
}

func (v itemView) parts() []itemPart {
	var out []itemPart
	for k, item := range v.list.items {
		if name, inside := item.partOf(v.path); inside {
			out = append(out, itemPart{k, name})
		}
	}
	return out
}

func (v itemView) part(name string) (at int, found bool) {
	parts := v.parts()
	k := slices.IndexFunc(parts, func(p itemPart) bool { return p.name == name })
	if k < 0 {
		return 0, false
	}
	return parts[k].at, true
}

func (v itemView) missing(other itemView) (field string, found bool) {
	for _, p := range other.parts() {
		if _, has := v.part(p.name); !has {
			return p.name, true
		}
	}
	return "", false
}

func compareItems(t Term, a, b bound, names scope) (bound, error) {
	if a.item == nil || b.item == nil {
		return bound{}, at(t, "%s compares %s with %s, and a rule compares an item with fields only with another one", t.Op, a.kind(), b.kind())
	}
	for i, v := range []*itemView{a.item, b.item} {
		if field, found := fieldOf(v.list.unread, v.path); found {
			return bound{}, at(t, "%s would compare the field %s of %s too, which a rule can't read; compare the other fields one by one", t.Op, field, t.Args[i].Text)
		}
	}
	for i, v := range []*itemView{a.item, b.item} {
		other := []*itemView{b.item, a.item}[i]
		if field, lacks := v.missing(*other); lacks {
			return bound{}, at(t, "%s compares two items with the same fields, and %s has no field %s", t.Op, t.Args[i].Text, field)
		}
	}
	var held []Expr
	for _, p := range a.item.parts() {
		x, y := a.item.list, b.item.list
		k, _ := b.item.part(p.name)
		switch one, two := x.items[p.at], y.items[k]; {
		case one.isList() || two.isList():
			return bound{}, at(t, "%s would compare the list %s of %s too, and Go has no %s for lists; compare the other fields one by one, and the items of the list with every", t.Op, p.name, t.Args[0].Text, t.Op)
		case one.isText() != two.isText() || x.itemType(p.at) != y.itemType(k):
			return bound{}, at(t, "%s compares two items whose fields have the same types, and the field %s of %s has another type than that of %s", t.Op, p.name, t.Args[0].Text, t.Args[1].Text)
		case one.isText():
			held = append(held, sameText(x.heldAt(p.at, a.item.at).list, y.heldAt(k, b.item.at).list, names))
		default:
			held = append(held, Apply(OpEq, Bool, x.leaf(p.at, a.item.at), y.leaf(k, b.item.at)))
		}
	}
	if len(held) == 0 {
		return bound{}, at(t, "%s has no field to compare in %s and %s", t.Op, t.Args[0].Text, t.Args[1].Text)
	}
	same := held[0]
	for _, h := range held[1:] {
		same = Both(same, h)
	}
	if t.Op == "!=" {
		same = Not(same)
	}
	return bound{expr: same}, nil
}

func sameText(a, b *listView, names scope) Expr {
	if a.memories == nil {
		a, b = b, a
	}
	out := Apply(OpEq, Bool, a.length, b.length)
	if b.memories != nil || b.start.Op != OpConst || b.length.Op != OpConst {
		v := names.fresh("a byte", address)
		same := Apply(OpEq, Bool, a.leaf(0, Read(v)), b.leaf(0, Read(v)))
		return Both(out, Apply(OpEvery, Bool, Read(v), numberOf(0), b.length, same))
	}
	for i, n := range b.bytes {
		out = Both(out, Apply(OpEq, Bool, a.leaf(0, numberOf(int64(i))), Const(Type{Bits: 8}, n)))
	}
	return out
}
