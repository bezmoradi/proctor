package golang

import (
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
	"math/big"
	"slices"
	"strings"

	"proctor/internal/proof"
)

const (
	mostBytes     = 1 << 48
	indexRange    = "index out of range"
	sliceRange    = "slice bounds out of range"
	firstFreeName = "first free address"
	memoryOf      = "memory of "
)

var (
	number     = proof.Type{Bits: intBits, Signed: true}
	textLeaves = []leaf{
		{names: []string{""}, of: number, kind: startLeaf},
		{names: []string{""}, of: number, kind: lengthLeaf},
	}
	listLeaves = append(slices.Clone(textLeaves),
		leaf{names: []string{""}, of: number, kind: capacityLeaf},
		leaf{names: []string{""}, of: proof.Bool, kind: listLeaf},
	)
)

type listField struct {
	first int
	names []string
	path  []int
	item  types.Type
}

func (f listField) isText() bool { return f.item == nil }

func (f listField) end() int {
	if f.isText() {
		return f.first + len(textLeaves)
	}
	return f.first + len(listLeaves)
}

type memory struct {
	group int
	size  int64
	of    types.Type
	item  layout
	vars  []proof.Variable
}

type list struct {
	start, length, capacity, set proof.Expr
}

func listOf(parts []proof.Expr) list {
	l := list{start: parts[0], length: parts[1]}
	if len(parts) == len(listLeaves) {
		l.capacity, l.set = parts[2], parts[3]
	}
	return l
}

func isList(t types.Type) bool {
	_, ok := t.Underlying().(*types.Slice)
	return ok
}

func isArray(t types.Type) bool {
	_, ok := t.Underlying().(*types.Array)
	return ok
}

func sameKind(from, to types.Type) bool {
	_, fromFields := from.Underlying().(*types.Struct)
	_, toFields := to.Underlying().(*types.Struct)
	if isArray(from) && isArray(to) {
		return true
	}
	return isText(from) && isText(to) || isList(from) && isList(to) || fromFields && toFields
}

func (s *source) fitsList(item types.Type) bool {
	return s.fitsItem(item) && len(s.layoutOf(item).leaves) > 0 && s.sizeOf(item) > 0
}

func (s *source) fitsItem(t types.Type) bool {
	if _, plain := typeOf(t); plain || isText(t) {
		return true
	}
	if s.fitting[t] {
		return false
	}
	s.fitting[t] = true
	defer delete(s.fitting, t)
	if isList(t) {
		return s.fitsList(itemOf(t))
	}
	if array, ok := t.Underlying().(*types.Array); ok {
		return s.fitsItem(array.Elem()) && s.layoutOf(t).known
	}
	fields, ok := t.Underlying().(*types.Struct)
	if !ok {
		return false
	}
	named, isNamed := types.Unalias(t).(*types.Named)
	if isNamed && named.TypeArgs().Len() > 0 {
		return false
	}
	for f := range fields.Fields() {
		if !isNamed && !s.fitsItem(f.Type()) {
			return false
		}
		if !s.reaches(f) {
			continue
		}
		if isArray(f.Type()) && s.leadsBack(f.Type(), map[types.Type]bool{}) {
			return false
		}
		_, nested := f.Type().Underlying().(*types.Struct)
		if (nested || isList(f.Type()) || isError(f.Type())) && !s.fitsItem(f.Type()) {
			return false
		}
	}
	return s.layoutOf(t).known
}

func (s *source) leadsBack(t types.Type, seen map[types.Type]bool) bool {
	if s.fitting[t] {
		return true
	}
	if seen[t] {
		return false
	}
	seen[t] = true
	switch u := t.Underlying().(type) {
	case *types.Slice:
		return s.leadsBack(u.Elem(), seen)
	case *types.Array:
		return s.leadsBack(u.Elem(), seen)
	case *types.Struct:
		for f := range u.Fields() {
			if s.reaches(f) && s.leadsBack(f.Type(), seen) {
				return true
			}
		}
	}
	return false
}

func (s *source) sizeOf(t types.Type) int64 { return sizes.Sizeof(t) }

func (t *translator) memory(item types.Type, at token.Pos) (*memory, error) {
	key, shown, l, size := "", "text", bytes8, int64(1)
	if item != nil {
		key, shown, l, size = listField{item: item}.key(), t.src.typeName(item), t.src.layoutOf(item), t.src.sizeOf(item)
	}
	if m := t.memories[key]; m != nil {
		if !m.item.sameShape(l) {
			return nil, t.unsupported("a list of a type declared twice, "+shown+",", at)
		}
		return m, nil
	}
	if len(t.memoryOrder) == 0 {
		t.free = t.variable(firstFreeName, number)
	}
	for _, inner := range l.lists {
		if _, err := t.memory(inner.item, at); err != nil {
			return nil, err
		}
	}
	m := &memory{group: len(t.memoryOrder), size: size, of: item, item: l, vars: l.variables(called(t.unique(memoryOf + shown)))}
	for i := range m.vars {
		m.vars[i].Type.Memory, m.vars[i].Aliases, m.vars[i].Nilable = true, nil, false
	}
	t.memories[key], t.memoryOrder = m, append(t.memoryOrder, m)
	return m, nil
}

func (t *translator) pointsIntoList() bool {
	return t.given != nil && slices.ContainsFunc(t.memoryOrder, func(m *memory) bool { return m.of != nil && holds(m.of, t.given.at.of) })
}

func holds(t, part types.Type) bool {
	if types.IdenticalIgnoreTags(t.Underlying(), part.Underlying()) {
		return true
	}
	switch u := t.Underlying().(type) {
	case *types.Struct:
		for f := range u.Fields() {
			if holds(f.Type(), part) {
				return true
			}
		}
	case *types.Array:
		return holds(u.Elem(), part)
	}
	return false
}

func (f listField) key() string {
	if f.isText() {
		return ""
	}
	return itemKey(f.item)
}

func itemKey(t types.Type) string {
	t = types.Unalias(t)
	if n, ok := t.(*types.Named); ok {
		o := n.Obj()
		if o.Pkg() == nil || o.Parent() == o.Pkg().Scope() {
			return types.TypeString(n, (*types.Package).Path)
		}
		return fmt.Sprintf("%s@%d", types.TypeString(n, (*types.Package).Path), o.Pos())
	}
	if list, ok := t.(*types.Slice); ok {
		return "[]" + itemKey(list.Elem())
	}
	if array, ok := t.(*types.Array); ok {
		return fmt.Sprintf("[%d]%s", array.Len(), itemKey(array.Elem()))
	}
	fields, ok := t.(*types.Struct)
	if !ok {
		return types.Typ[t.(*types.Basic).Kind()].Name()
	}
	var b strings.Builder
	b.WriteString("struct{")
	for f := range fields.Fields() {
		fmt.Fprintf(&b, "%s %t %s;", f.Id(), f.Embedded(), itemKey(f.Type()))
	}
	return b.String() + "}"
}

func (t *translator) lists(l layout, vars []proof.Variable, name naming, at token.Pos) ([]proof.List, error) {
	var out []proof.List
	for _, f := range l.lists {
		m, err := t.memory(f.item, at)
		if err != nil {
			return nil, err
		}
		names := name.all(f.names)
		own := proof.List{
			Name: names[0], Aliases: names[1:], Unnamed: vars[f.first].Unnamed, Within: vars[f.first].Within,
			Start: vars[f.first].Name, Length: vars[f.first+1].Name, Most: mostBytes / m.size,
		}
		if !f.isText() {
			own.Capacity, own.Set = vars[f.first+2].Name, vars[f.first+3].Name
		}
		own.Items, own.Unread = t.heldBy(m)
		out = append(out, own)
	}
	return out, nil
}

func (t *translator) heldBy(m *memory) (items []proof.Item, unread []string) {
	for i := 0; i < len(m.item.leaves); i++ {
		leaf := m.item.leaves[i]
		item := proof.Item{Name: leaf.names[0], Aliases: leaf.names[1:], Memory: m.vars[i].Name}
		if leaf.kind == startLeaf {
			f := m.item.lists[slices.IndexFunc(m.item.lists, func(f listField) bool { return f.first == i })]
			inner := t.memories[f.key()]
			item.Length = m.vars[i+1].Name
			if f.isText() {
				item.Text = inner.vars[0].Name
			} else {
				item.Capacity, item.Set, item.Most = m.vars[i+2].Name, m.vars[i+3].Name, mostBytes/inner.size
				item.Items, item.Unread = t.heldBy(inner)
			}
			i = f.end() - 1
		}
		items = append(items, item)
	}
	for _, h := range m.item.hidden {
		if !h.blank {
			unread = append(unread, h.names...)
		}
	}
	return items, unread
}

func (t *translator) indexed(e *ast.IndexExpr) (value, error) {
	of := t.src.info.TypeOf(e.X)
	if isArray(of) {
		return t.indexedArray(e)
	}
	if !isText(of) && !isList(of) {
		return value{}, t.unsupported(t.describe(e), e.Pos())
	}
	x, err := t.expr(e.X)
	if err != nil {
		return value{}, err
	}
	i, err := t.scalar(e.Index)
	if err != nil {
		return value{}, err
	}
	from := listOf(x.parts)
	t.panicIf(e.Lbrack, proof.Not(within(i, from.length, proof.OpLt)), indexRange)
	return t.item(from, itemOf(of), asNumber(i), e.Pos())
}

func itemOf(list types.Type) types.Type {
	if s, ok := list.Underlying().(*types.Slice); ok {
		return s.Elem()
	}
	return nil
}

func (t *translator) item(from list, of types.Type, i proof.Expr, at token.Pos) (value, error) {
	m, err := t.memory(of, at)
	if err != nil {
		return value{}, err
	}
	out := value{of: of, parts: make([]proof.Expr, len(m.vars))}
	if of == nil {
		out.of = types.Typ[types.Uint8]
	}
	for k, v := range m.vars {
		t.order.reads[v.Name] = of != nil
		out.parts[k] = itemAt(v, proof.Apply(proof.OpAdd, number, from.start, i))
	}
	return out, nil
}

func itemAt(m proof.Variable, address proof.Expr) proof.Expr {
	return proof.Apply(proof.OpItem, proof.Type{Bits: m.Type.Bits, Signed: m.Type.Signed}, proof.Read(m), address)
}

func (t *translator) sliced(e *ast.SliceExpr) (value, error) {
	of := t.src.info.TypeOf(e.X)
	if !isText(of) && !isList(of) {
		return value{}, t.unsupported(t.describe(e), e.Pos())
	}
	x, err := t.expr(e.X)
	if err != nil {
		return value{}, err
	}
	whole := listOf(x.parts)
	room := whole.length
	if isList(of) {
		room = whole.capacity
	}
	ends := []proof.Expr{proof.Const(number, new(big.Int)), whole.length, room}
	for i, end := range []ast.Expr{e.Low, e.High, e.Max} {
		if end == nil {
			continue
		}
		if ends[i], err = t.scalar(end); err != nil {
			return value{}, err
		}
	}
	low, high, most := ends[0], ends[1], ends[2]
	fits := allOf([]proof.Expr{within(most, room, proof.OpLe), within(high, asNumber(most), proof.OpLe), within(low, asNumber(high), proof.OpLe)})
	t.panicIf(e.Lbrack, proof.Not(fits), sliceRange)
	less := func(end proof.Expr) proof.Expr { return proof.Apply(proof.OpSub, number, asNumber(end), asNumber(low)) }
	out := value{of: t.src.info.TypeOf(e), parts: []proof.Expr{proof.Apply(proof.OpAdd, number, whole.start, asNumber(low)), less(high)}}
	if isList(of) {
		out.parts = append(out.parts, less(most), whole.set)
	}
	return out, nil
}

func (t *translator) measured(e *ast.CallExpr, of types.Type, part func(list) proof.Expr) (value, error) {
	x, err := t.expr(e.Args[0])
	if err != nil {
		return value{}, err
	}
	if isText(x.of) || isList(x.of) {
		return known(of, part(listOf(x.parts))), nil
	}
	return value{}, t.unsupported(t.describe(e), e.Pos())
}

func within(i, bound proof.Expr, compare proof.Op) proof.Expr {
	if !i.Type.Signed && i.Type.Bits == number.Bits {
		return proof.Apply(compare, proof.Bool, i, proof.Apply(proof.OpConvert, i.Type, bound))
	}
	below := proof.Apply(compare, proof.Bool, asNumber(i), bound)
	if !i.Type.Signed || i.Op == proof.OpConst && i.Number.Sign() >= 0 {
		return below
	}
	return proof.Both(proof.Apply(proof.OpLe, proof.Bool, zero(number), asNumber(i)), below)
}

func asNumber(e proof.Expr) proof.Expr {
	switch {
	case e.Type == number:
		return e
	case e.Op == proof.OpConst && e.Number.IsInt64():
		return proof.Const(number, e.Number)
	}
	return proof.Apply(proof.OpConvert, number, e)
}

func allOf(truths []proof.Expr) proof.Expr {
	if len(truths) == 0 {
		return proof.Truth(true)
	}
	out := truths[0]
	for _, next := range truths[1:] {
		out = proof.Both(out, next)
	}
	return out
}

func (t *translator) outermost(e *ast.CallExpr, of types.Type, further func(x, best proof.Expr) proof.Expr) (value, error) {
	if _, plain := typeOf(of); !plain {
		return value{}, t.unsupported(t.describe(e)+" (values of type "+t.src.typeName(of)+")", e.Pos())
	}
	given, err := t.gives(e.Args, of)
	if err != nil {
		return value{}, err
	}
	best := t.fresh("outermost", of)
	t.assign(e.Pos(), best.vars, given[0].parts)
	for _, x := range given[1:] {
		t.emit(proof.Step{Kind: proof.StepBranch, Place: t.src.place(e.Lparen), Condition: further(x.parts[0], best.parts[0]), Then: []proof.Step{t.step(proof.StepAssign, e.Lparen, best.vars, x.parts)}})
	}
	return best, nil
}
