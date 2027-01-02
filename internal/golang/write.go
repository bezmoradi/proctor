package golang

import (
	"fmt"
	"go/ast"
	"go/constant"
	"go/token"
	"go/types"
	"math/big"

	"proctor/internal/proof"
)

const (
	mostItems     = 256
	largeBytes    = 1 << 30
	makeLength    = "makeslice: len out of range"
	makeCapacity  = "makeslice: cap out of range"
	growLength    = "growslice: len out of range"
	startName     = "start"
	capacityName  = "capacity"
	allocatedName = "new"
)

type spot struct {
	from   list
	memory *memory
	index  proof.Expr
	of     types.Type
	field  string
	array  types.Type
	leaves span
	at     token.Pos
}

type writes struct {
	targets []proof.Variable
	values  []proof.Expr
}

func (w *writes) set(v proof.Variable, e proof.Expr) {
	if e.Op != proof.OpVar || e.Name != v.Name {
		w.targets, w.values = append(w.targets, v), append(w.values, e)
	}
}

func (t *translator) write(at token.Pos, w writes) { t.assign(at, w.targets, w.values) }

func plus(a, b proof.Expr) proof.Expr {
	switch {
	case a.Op == proof.OpConst && a.Number.Sign() == 0:
		return b
	case b.Op == proof.OpConst && b.Number.Sign() == 0:
		return a
	case a.Op == proof.OpConst && b.Op == proof.OpConst:
		return proof.Const(number, new(big.Int).Add(a.Number, b.Number))
	case a.Op == proof.OpAdd && a.Args[1].Op == proof.OpConst && b.Op == proof.OpConst:
		return plus(a.Args[0], plus(a.Args[1], b))
	}
	return proof.Apply(proof.OpAdd, number, a, b)
}

func least(a, b proof.Expr) proof.Expr {
	return proof.Apply(proof.OpChoose, number, proof.Apply(proof.OpLe, proof.Bool, a, b), a, b)
}

func (t *translator) spot(e ast.Expr) (*spot, error) {
	switch e := ast.Unparen(e).(type) {
	case *ast.IndexExpr:
		of := t.src.info.TypeOf(e.X)
		if isArray(of) {
			return t.spotInArray(e)
		}
		if !isList(of) {
			return nil, nil
		}
		x, err := t.expr(e.X)
		if err != nil {
			return nil, err
		}
		i, err := t.scalar(e.Index)
		if err != nil {
			return nil, err
		}
		m, err := t.memory(itemOf(of), e.Pos())
		if err != nil {
			return nil, err
		}
		return &spot{from: listOf(x.parts), memory: m, index: i, of: itemOf(of), leaves: span{0, len(m.vars)}, at: e.Lbrack}, nil
	case *ast.SelectorExpr:
		selection := t.src.info.Selections[e]
		if selection == nil || selection.Kind() != types.FieldVal {
			return nil, nil
		}
		s, err := t.spot(e.X)
		if s == nil || err != nil {
			return nil, err
		}
		for _, i := range selection.Index() {
			fields, ok := s.of.Underlying().(*types.Struct)
			if !ok {
				return nil, t.unsupported(t.describe(e), e.Pos())
			}
			part := t.src.layoutOf(s.of).fields[i]
			s.leaves = span{s.leaves.from + part.from, s.leaves.from + part.to}
			s.of = fields.Field(i).Type()
			s.field += "." + fields.Field(i).Name()
		}
		return s, nil
	}
	return nil, nil
}

func (t *translator) spotInArray(e *ast.IndexExpr) (*spot, error) {
	s, err := t.spot(e.X)
	if s == nil || err != nil {
		return nil, err
	}
	l := t.src.layoutOf(s.of)
	i, constant := t.src.constantIndex(e.Index)
	if !constant || !l.known {
		return nil, t.unsupported("an assignment to "+t.describe(e), e.Pos())
	}
	s.leaves = span{s.leaves.from + l.fields[i].from, s.leaves.from + l.fields[i].to}
	s.array = outermost(s.array, s.of)
	s.of = s.of.Underlying().(*types.Array).Elem()
	s.field += indexName(i)
	return s, nil
}

func outermost(array, of types.Type) types.Type {
	if array != nil {
		return array
	}
	return of
}

func (s *spot) address() proof.Expr { return plus(s.from.start, asNumber(s.index)) }

func (t *translator) check(s *spot) {
	t.panicIf(s.at, proof.Not(within(s.index, s.from.length, proof.OpLt)), indexRange)
}

func (t *translator) held(s *spot) value {
	out := value{of: s.of}
	for _, v := range s.memory.vars[s.leaves.from:s.leaves.to] {
		t.order.reads[v.Name] = true
		out.parts = append(out.parts, itemAt(v, s.address()))
	}
	return out
}

func (t *translator) put(at token.Pos, spots []*spot, values []value) error {
	var w writes
	place := map[string]int{}
	for i, s := range spots {
		if s == nil {
			continue
		}
		if err := t.overwritesItem(s, at); err != nil {
			return err
		}
		for k, v := range s.memory.vars[s.leaves.from:s.leaves.to] {
			n, written := place[v.Name]
			if !written {
				n = len(w.targets)
				place[v.Name] = n
				w.targets, w.values = append(w.targets, v), append(w.values, proof.Read(v))
			}
			w.values[n] = proof.Apply(proof.OpPut, v.Type, w.values[n], s.address(), values[i].parts[k])
		}
	}
	t.write(at, w)
	return nil
}

func (t *translator) pin(s *spot) {
	for _, e := range []*proof.Expr{&s.index, &s.from.start, &s.from.length} {
		if e.Op != proof.OpConst {
			*e = proof.Read(t.temporary(s.at, *e))
		}
	}
}

func (t *translator) claim(at token.Pos, needed, most proof.Expr) (start, capacity proof.Expr) {
	from, size := t.variable(startName, number), t.variable(capacityName, number)
	claimed := t.step(proof.StepRoom, at, []proof.Variable{from, size, t.free}, []proof.Expr{needed, most})
	claimed.Place.Site = t.watching.room
	t.emit(claimed)
	return proof.Read(from), proof.Read(size)
}

type piece struct {
	values []value
	from   list
	source *memory
	blank  proof.Expr
}

func (p piece) count() proof.Expr {
	switch {
	case p.source != nil:
		return p.from.length
	case p.blank.Op != "":
		return p.blank
	}
	return numberOf(int64(len(p.values)))
}

func (p piece) onto(memory proof.Expr, leaf int, at proof.Expr) proof.Expr {
	if p.source != nil {
		return proof.Apply(proof.OpCopy, memory.Type, memory, at, proof.Read(p.source.vars[leaf]), p.from.start, p.from.length)
	}
	if p.blank.Op != "" {
		return proof.Apply(proof.OpFill, memory.Type, memory, at, p.blank, zero(itemType(proof.Variable{Type: memory.Type})))
	}
	for i, v := range p.values {
		memory = proof.Apply(proof.OpPut, memory.Type, memory, plus(at, numberOf(int64(i))), v.parts[leaf])
	}
	return memory
}

func constantPiece(text string) piece {
	var p piece
	for i := range len(text) {
		p.values = append(p.values, known(types.Typ[types.Uint8], proof.Const(byteType, big.NewInt(int64(text[i])))))
	}
	return p
}

func (t *translator) piece(e ast.Expr) (piece, error) {
	v, err := t.compared(e)
	if err != nil {
		return piece{}, err
	}
	if v.text != nil {
		if len(*v.text) > mostTextBytes {
			return piece{}, t.unsupported(fmt.Sprintf("a constant text of more than %d bytes", mostTextBytes), e.Pos())
		}
		_, err := t.memory(nil, e.Pos())
		return constantPiece(*v.text), err
	}
	if v.null {
		return piece{}, nil
	}
	m, err := t.memory(itemOf(v.of), e.Pos())
	if err != nil {
		return piece{}, err
	}
	if m.of != nil {
		t.marks(m)
	}
	return piece{from: listOf(v.parts), source: m}, nil
}

func (t *translator) marks(m *memory) {
	for _, v := range m.vars {
		t.order.reads[v.Name] = true
	}
}

func (t *translator) allocate(at token.Pos, of types.Type, m *memory, start, length, capacity proof.Expr, blank bool, pieces ...piece) value {
	out := t.fresh(allocatedName, of)
	var w writes
	for k, v := range m.vars {
		memory, to := proof.Read(v), start
		if blank {
			memory = t.blank(m, k, start, capacity)
		}
		for _, p := range pieces {
			memory = p.onto(memory, k, to)
			to = plus(to, p.count())
		}
		w.set(v, memory)
	}
	parts := []proof.Expr{start, length, capacity, proof.Truth(true)}
	for i, v := range out.vars {
		w.set(v, parts[i])
	}
	t.write(at, w)
	return value{of: of, parts: reads(out.vars)}
}

func (t *translator) blank(m *memory, leaf int, from, count proof.Expr) proof.Expr {
	v := m.vars[leaf]
	return proof.Apply(proof.OpFill, v.Type, proof.Read(v), from, count, zero(itemType(v)))
}

func (t *translator) listed(e *ast.CompositeLit, of types.Type) (value, error) {
	if !t.src.layoutOf(of).known {
		return value{}, t.unsupported("a composite literal of type "+t.src.typeName(of), e.Pos())
	}
	m, err := t.memory(itemOf(of), e.Pos())
	if err != nil {
		return value{}, err
	}
	given, err := t.itemsOf(e, itemOf(of))
	if err != nil {
		return value{}, err
	}
	if len(given) == 0 {
		return value{of: of, parts: []proof.Expr{zero(number), zero(number), zero(number), proof.Truth(true)}}, nil
	}
	count := numberOf(int64(len(given)))
	start, _ := t.claim(e.Pos(), count, count)
	return t.allocate(e.Pos(), of, m, start, count, count, false, piece{values: given}), nil
}

func (t *translator) itemsOf(e *ast.CompositeLit, of types.Type) ([]value, error) {
	given := map[int64]value{}
	next, length := int64(0), int64(0)
	for _, element := range e.Elts {
		if pair, keyed := element.(*ast.KeyValueExpr); keyed {
			next, _ = constant.Int64Val(constant.ToInt(t.src.info.Types[pair.Key].Value))
			element = pair.Value
		}
		if next >= mostItems {
			return nil, t.unsupported(fmt.Sprintf("a list literal of more than %d items", mostItems), e.Pos())
		}
		var err error
		if given[next], err = t.give(element, of); err != nil {
			return nil, err
		}
		next++
		length = max(length, next)
	}
	items := make([]value, length)
	for i := range items {
		v, set := given[int64(i)]
		if !set {
			v = value{of: of, parts: zeros(t.src.layoutOf(of))}
		}
		items[i] = v
	}
	return items, nil
}

func (t *translator) made(e *ast.CallExpr, of types.Type) (value, error) {
	if !isList(of) || !t.src.layoutOf(of).known {
		return value{}, t.unsupported("a call of make for a value of type "+t.src.typeName(of), e.Pos())
	}
	m, err := t.memory(itemOf(of), e.Pos())
	if err != nil {
		return value{}, err
	}
	sizes := make([]proof.Expr, len(e.Args)-1)
	for i, a := range e.Args[1:] {
		if sizes[i], err = t.scalar(a); err != nil {
			return value{}, err
		}
	}
	most := numberOf(mostBytes / m.size)
	t.unlessFits(e.Pos(), within(sizes[0], most, proof.OpLe), makeLength)
	length := asNumber(sizes[0])
	capacity := length
	if len(sizes) > 1 {
		capacity = asNumber(sizes[1])
		t.unlessFits(e.Pos(), proof.Both(within(sizes[1], most, proof.OpLe), proof.Apply(proof.OpLe, proof.Bool, length, capacity)), makeCapacity)
	}
	t.large(e.Pos(), m, capacity)
	start, _ := t.claim(e.Pos(), capacity, capacity)
	return t.allocate(e.Pos(), of, m, start, length, capacity, true), nil
}

func (t *translator) large(at token.Pos, m *memory, items proof.Expr) {
	fits := proof.Apply(proof.OpLe, proof.Bool, items, numberOf(largeBytes/m.size))
	if !alwaysFits(fits) {
		t.steps = append(t.steps, proof.Step{Kind: proof.StepLarge, Place: t.src.place(at), Condition: proof.Not(fits)})
	}
}

func (t *translator) unlessFits(at token.Pos, fits proof.Expr, what string) {
	if !alwaysFits(fits) {
		t.panicIf(at, proof.Not(fits), what)
	}
}

func alwaysFits(e proof.Expr) bool {
	if e.Op == proof.OpAnd {
		return alwaysFits(e.Args[0]) && alwaysFits(e.Args[1])
	}
	return e.Op == proof.OpLe && e.Args[0].Op == proof.OpConst && e.Args[1].Op == proof.OpConst && e.Args[0].Number.Cmp(e.Args[1].Number) <= 0
}

func (t *translator) appended(e *ast.CallExpr, of types.Type, into []proof.Variable) (value, error) {
	var out value
	err := t.written(e.Pos(), "an append", func() error {
		var err error
		out, err = t.append(e, of, into)
		return err
	})
	return out, err
}

func (t *translator) append(e *ast.CallExpr, of types.Type, into []proof.Variable) (value, error) {
	if !t.src.layoutOf(of).known {
		return value{}, t.unsupported("a call of append for a value of type "+t.src.typeName(of), e.Pos())
	}
	m, err := t.memory(itemOf(of), e.Pos())
	if err != nil {
		return value{}, err
	}
	if err := t.overwritesItem(&spot{memory: m, of: m.of}, e.Pos()); err != nil {
		return value{}, err
	}
	base, err := t.give(e.Args[0], of)
	if err != nil {
		return value{}, err
	}
	x := listOf(base.parts)
	var more piece
	if size := t.addedByMake(e); size != nil {
		if more.blank, err = t.added(e.Pos(), size, x, mostBytes/m.size); err == nil {
			t.large(e.Pos(), m, more.blank)
		}
	} else if e.Ellipsis.IsValid() {
		more, err = t.piece(e.Args[1])
	} else {
		more.values, err = t.gives(e.Args[1:], itemOf(of))
	}
	if err != nil {
		return value{}, err
	}
	if into == nil {
		into = t.fresh(allocatedName, of).vars
	}
	to, count := listVars(into), more.count()
	length, set := plus(x.length, count), anyOf(x.set, more)
	t.enterRoom(e)
	inPlace := t.inside(func() {
		var w writes
		for k, v := range m.vars {
			w.set(v, more.onto(proof.Read(v), k, plus(x.start, x.length)))
		}
		w.set(to.start, x.start)
		w.set(to.capacity, x.capacity)
		w.set(to.length, length)
		w.set(to.set, set)
		t.write(e.Pos(), w)
	})
	grown := t.inside(func() { t.grow(e.Pos(), m, x, more, length, set, to) })
	t.emit(proof.Step{Kind: proof.StepBranch, Place: t.src.place(e.Pos()), Condition: proof.Apply(proof.OpLe, proof.Bool, length, x.capacity), Then: inPlace, Else: grown})
	t.leaveRoom(e, proof.Read(to.capacity))
	return value{of: of, parts: reads(into)}, nil
}

func (t *translator) addedByMake(e *ast.CallExpr) ast.Expr {
	if !e.Ellipsis.IsValid() {
		return nil
	}
	call, ok := ast.Unparen(e.Args[1]).(*ast.CallExpr)
	if !ok || t.builtin(call) != "make" || len(call.Args) != 2 {
		return nil
	}
	return call.Args[1]
}

func (t *translator) added(at token.Pos, size ast.Expr, x list, most int64) (proof.Expr, error) {
	n, err := t.scalar(size)
	if err != nil {
		return proof.Expr{}, err
	}
	count, longest := asNumber(n), numberOf(most)
	atMost := func(a, b proof.Expr) proof.Expr { return proof.Apply(proof.OpLe, proof.Bool, a, b) }
	if n.Type.Signed || n.Type.Bits == number.Bits {
		t.unlessFits(at, atMost(zero(number), count), makeLength)
	}
	if fits := atMost(count, longest); !alwaysFits(fits) {
		t.panicIfEither(at, proof.Not(fits), growLength, makeLength)
	}
	if few := atMost(count, numberOf(most/2)); !alwaysFits(few) {
		beside := atMost(count, proof.Apply(proof.OpSub, number, longest, x.length))
		tooLong := t.inside(func() {
			t.claim(at, count, longest)
			t.panicStep(at, growLength)
		})
		t.emit(proof.Step{Kind: proof.StepBranch, Place: t.src.place(at), Condition: proof.Either(few, beside), Else: tooLong})
		t.order.panics++
		t.order.kinds[growLength] = true
	}
	return count, nil
}

func anyOf(set proof.Expr, more piece) proof.Expr {
	switch {
	case more.source != nil || more.blank.Op != "":
		return proof.Either(set, proof.Apply(proof.OpLt, proof.Bool, zero(number), more.count()))
	case len(more.values) > 0:
		return proof.Truth(true)
	}
	return set
}

func (t *translator) gives(list []ast.Expr, to types.Type) ([]value, error) {
	out := make([]value, len(list))
	for i, e := range list {
		var err error
		if out[i], err = t.give(e, to); err != nil {
			return nil, err
		}
	}
	return out, nil
}

func (t *translator) grow(at token.Pos, m *memory, x list, more piece, length, set proof.Expr, to variables) {
	start, capacity := t.claim(at, length, numberOf(mostBytes/m.size))
	var w writes
	for k, v := range m.vars {
		moved := proof.Apply(proof.OpCopy, v.Type, proof.Read(v), start, proof.Read(v), x.start, x.length)
		moved = more.onto(moved, k, plus(start, x.length))
		spare := proof.Apply(proof.OpSub, number, capacity, length)
		w.set(v, proof.Apply(proof.OpFill, v.Type, moved, plus(start, length), spare, zero(itemType(v))))
	}
	w.set(to.start, start)
	w.set(to.length, length)
	w.set(to.capacity, capacity)
	w.set(to.set, set)
	t.write(at, w)
}

type variables struct {
	start, length, capacity, set proof.Variable
}

func listVars(v []proof.Variable) variables { return variables{v[0], v[1], v[2], v[3]} }

func (t *translator) copied(e *ast.CallExpr) (proof.Expr, error) {
	var count proof.Expr
	err := t.written(e.Pos(), "a copy", func() error {
		x, err := t.expr(e.Args[0])
		if err != nil {
			return err
		}
		y, err := t.expr(e.Args[1])
		if err != nil {
			return err
		}
		if x.null || y.null || !isList(x.of) {
			return t.unsupported("this call of copy", e.Pos())
		}
		into, err := t.memory(itemOf(x.of), e.Pos())
		if err != nil {
			return err
		}
		if err := t.overwritesItem(&spot{memory: into, of: into.of}, e.Pos()); err != nil {
			return err
		}
		source, err := t.memory(itemOf(y.of), e.Pos())
		if err != nil {
			return err
		}
		to, from := listOf(x.parts), listOf(y.parts)
		count = proof.Read(t.set("copied", e.Pos(), least(to.length, from.length)))
		var w writes
		for k, v := range into.vars {
			w.set(v, proof.Apply(proof.OpCopy, v.Type, proof.Read(v), to.start, proof.Read(source.vars[k]), from.start, count))
		}
		t.write(e.Pos(), w)
		return nil
	})
	return count, err
}

func (t *translator) cleared(e *ast.CallExpr) error {
	return t.written(e.Pos(), "a clear", func() error {
		of := t.src.info.TypeOf(e.Args[0])
		if !isList(of) {
			return t.unsupported("a call of clear for a value of type "+t.src.typeName(of), e.Pos())
		}
		x, err := t.expr(e.Args[0])
		if err != nil {
			return err
		}
		m, err := t.memory(itemOf(of), e.Pos())
		if err != nil {
			return err
		}
		if err := t.overwritesItem(&spot{memory: m, of: m.of}, e.Pos()); err != nil {
			return err
		}
		from := listOf(x.parts)
		var w writes
		for k, v := range m.vars {
			w.set(v, t.blank(m, k, from.start, from.length))
		}
		t.write(e.Pos(), w)
		return nil
	})
}

func isBytes(t types.Type) bool {
	s, ok := t.Underlying().(*types.Slice)
	if !ok {
		return false
	}
	of, plain := typeOf(s.Elem())
	return plain && of == byteType
}

func (t *translator) asBytes(e *ast.CallExpr, to types.Type) (value, error) {
	from, err := t.piece(e.Args[0])
	if err != nil {
		return value{}, err
	}
	m, err := t.memory(itemOf(to), e.Pos())
	if err != nil {
		return value{}, err
	}
	t.enterRoom(e)
	start, capacity := t.claim(e.Pos(), from.count(), numberOf(mostBytes))
	t.leaveRoom(e, capacity)
	return t.allocate(e.Pos(), to, m, start, from.count(), capacity, true, from), nil
}

func (t *translator) asText(at token.Pos, to types.Type, pieces ...piece) (value, error) {
	m, err := t.memory(nil, at)
	if err != nil {
		return value{}, err
	}
	length := zero(number)
	for _, p := range pieces {
		length = plus(length, p.count())
	}
	start, _ := t.claim(at, length, least(length, numberOf(mostBytes)))
	return t.allocate(at, to, m, start, length, length, false, pieces...), nil
}

func (t *translator) joined(e ast.Expr, of types.Type) (value, error) {
	pieces, err := t.pieces(e)
	if err != nil {
		return value{}, err
	}
	return t.asText(e.Pos(), of, pieces...)
}

func (t *translator) pieces(e ast.Expr) ([]piece, error) {
	whole := ast.Unparen(e)
	if join, ok := whole.(*ast.BinaryExpr); ok && t.src.info.Types[whole].Value == nil {
		left, err := t.pieces(join.X)
		if err != nil {
			return nil, err
		}
		right, err := t.pieces(join.Y)
		return append(left, right...), err
	}
	p, err := t.piece(e)
	return []piece{p}, err
}

func (t *translator) extended(x value, s *ast.AssignStmt) (value, error) {
	if s.Tok != token.ADD_ASSIGN {
		return value{}, t.unsupported("the operator "+s.Tok.String(), s.TokPos)
	}
	m, err := t.memory(nil, s.Pos())
	if err != nil {
		return value{}, err
	}
	more, err := t.pieces(s.Rhs[0])
	if err != nil {
		return value{}, err
	}
	return t.asText(s.TokPos, x.of, append([]piece{{from: listOf(x.parts), source: m}}, more...)...)
}
