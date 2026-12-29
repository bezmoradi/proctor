package golang

import (
	"go/ast"
	"go/token"
	"go/types"
	"maps"

	"proctor/internal/proof"
)

const intBits = 64

var basicTypes = map[types.BasicKind]proof.Type{
	types.Bool: proof.Bool, types.UntypedBool: proof.Bool,
	types.Int: {Bits: intBits, Signed: true}, types.Uint: {Bits: intBits},
	types.Int8: {Bits: 8, Signed: true}, types.Uint8: {Bits: 8},
	types.Int16: {Bits: 16, Signed: true}, types.Uint16: {Bits: 16},
	types.Int32: {Bits: 32, Signed: true}, types.Uint32: {Bits: 32},
	types.Int64: {Bits: 64, Signed: true}, types.Uint64: {Bits: 64},
}

var integerOperators = map[token.Token]proof.Op{
	token.ADD: proof.OpAdd, token.SUB: proof.OpSub, token.MUL: proof.OpMul,
	token.AND: proof.OpAnd, token.OR: proof.OpOr, token.XOR: proof.OpXor,
}

func typeOf(t types.Type) (proof.Type, bool) {
	b, ok := t.Underlying().(*types.Basic)
	if !ok {
		return proof.Type{}, false
	}
	out, ok := basicTypes[b.Kind()]
	return out, ok
}

func (t *translator) unary(e *ast.UnaryExpr) (proof.Expr, error) {
	var op proof.Op
	switch e.Op {
	case token.ADD:
		return t.scalar(e.X)
	case token.SUB:
		op = proof.OpNeg
	case token.XOR, token.NOT:
		op = proof.OpNot
	default:
		return proof.Expr{}, t.unsupported(t.describe(e), e.Pos())
	}
	x, err := t.scalar(e.X)
	if err != nil {
		return proof.Expr{}, err
	}
	if op == proof.OpNeg {
		t.mayWrap(proof.OpSub, e, e.OpPos, zero(x.Type), x)
	}
	return proof.Apply(op, x.Type, x), nil
}

func (t *translator) operation(e *ast.BinaryExpr) (proof.Expr, error) {
	switch e.Op {
	case token.LAND, token.LOR:
		return t.shortCircuit(e)
	case token.EQL, token.NEQ:
		x, err := t.compared(e.X)
		if err != nil {
			return proof.Expr{}, err
		}
		y, err := t.compared(e.Y)
		if err != nil {
			return proof.Expr{}, err
		}
		same, err := t.equal(x, y, e.OpPos)
		if err == nil && e.Op == token.NEQ {
			same = proof.Not(same)
		}
		return same, err
	}
	if isText(t.src.info.TypeOf(e.X)) {
		return proof.Expr{}, t.unsupported("the operator "+e.Op.String(), e.OpPos)
	}
	x, err := t.scalar(e.X)
	if err != nil {
		return proof.Expr{}, err
	}
	return t.binary(e.Op, e, e.OpPos, x, e.Y)
}

func (t *translator) equal(x, y value, at token.Pos) (proof.Expr, error) {
	if x.null {
		x, y = y, x
	}
	switch {
	case y.null && x.to != nil:
		return proof.Not(x.to.set), nil
	case y.null && !x.null && isError(x.of):
		return proof.Not(x.parts[0]), nil
	case y.null && !x.null && isList(x.of):
		return proof.Not(listOf(x.parts).set), nil
	case x.to != nil && y.to != nil:
		return proof.Expr{}, t.unsupported("a comparison of two pointers", at)
	case x.null || y.null || x.to != nil || y.to != nil:
		return proof.Expr{}, t.unsupported("this comparison with nil", at)
	}
	l := t.src.layoutOf(x.of)
	if !l.comparable() || !l.sameShape(t.src.layoutOf(y.of)) {
		return proof.Expr{}, t.unsupported("a comparison of values of type "+t.src.typeName(x.of), at)
	}
	if y.text != nil {
		x, y = y, x
	}
	if x.text == nil && len(l.lists) == 0 {
		return samePlain(x.parts, y.parts), nil
	}
	bytes, err := t.memory(nil, at)
	if err != nil {
		return proof.Expr{}, err
	}
	if x.text != nil {
		return sameAsConstant(bytes, y, *x.text), nil
	}
	var same []proof.Expr
	from := 0
	for _, text := range l.lists {
		same = append(same, samePlain(x.parts[from:text.first], y.parts[from:text.first]))
		from = text.end()
		same = append(same, t.sameText(bytes, listOf(x.parts[text.first:from]), listOf(y.parts[text.first:from])))
	}
	return allOf(append(same, samePlain(x.parts[from:], y.parts[from:]))), nil
}

func samePlain(x, y []proof.Expr) proof.Expr {
	same := make([]proof.Expr, len(x))
	for i := range x {
		same[i] = proof.Apply(proof.OpEq, proof.Bool, x[i], y[i])
	}
	return allOf(same)
}

func (t *translator) shortCircuit(e *ast.BinaryExpr) (proof.Expr, error) {
	var out proof.Expr
	var inner order
	err := t.ordered(e.Pos(), func() error {
		x, err := t.scalar(e.X)
		if err != nil {
			return err
		}
		out, err = t.lazily(e.Op, e.OpPos, x, func() (proof.Expr, error) { return t.scalar(e.Y) })
		inner = t.order
		return err
	})
	maps.Copy(t.order.reads, inner.reads)
	return out, err
}

func (t *translator) lazily(op token.Token, at token.Pos, x proof.Expr, right func() (proof.Expr, error)) (proof.Expr, error) {
	var y proof.Expr
	var err error
	left := t.order
	t.order = newOrder()
	steps := t.inside(func() { y, err = right() })
	t.order.add(left)
	if err != nil {
		return proof.Expr{}, err
	}
	known, needed := proof.OpAnd, x
	if op == token.LOR {
		known, needed = proof.OpOr, proof.Not(x)
	}
	if onlyWatches(steps) {
		if len(steps) > 0 {
			t.watchBranch(at, needed, steps)
		}
		return proof.Apply(known, proof.Bool, x, y), nil
	}
	v := t.temporary(at, x)
	steps = append(steps, t.step(proof.StepAssign, at, []proof.Variable{v}, []proof.Expr{y}))
	t.emit(proof.Step{Kind: proof.StepBranch, Place: t.src.place(at), Condition: needed, Then: steps})
	return proof.Read(v), nil
}

func (t *translator) binary(op token.Token, whole ast.Node, at token.Pos, x proof.Expr, right ast.Expr) (proof.Expr, error) {
	y, err := t.operand(op, right)
	if err != nil {
		return proof.Expr{}, err
	}
	if wraps, ok := wrappingOperators[op]; ok {
		defer t.mayWrap(wraps, whole, at, x, y)
	}
	switch op {
	case token.SHL, token.SHR:
		return t.shift(op, at, x, y), nil
	case token.LSS:
		return proof.Apply(proof.OpLt, proof.Bool, x, y), nil
	case token.LEQ:
		return proof.Apply(proof.OpLe, proof.Bool, x, y), nil
	case token.GTR:
		return proof.Apply(proof.OpLt, proof.Bool, y, x), nil
	case token.GEQ:
		return proof.Apply(proof.OpLe, proof.Bool, y, x), nil
	case token.QUO:
		return t.division(proof.OpDiv, at, x, y), nil
	case token.REM:
		return t.division(proof.OpRem, at, x, y), nil
	case token.AND_NOT:
		return proof.Apply(proof.OpAnd, x.Type, x, proof.Apply(proof.OpNot, y.Type, y)), nil
	}
	if known, ok := integerOperators[op]; ok {
		return proof.Apply(known, x.Type, x, y), nil
	}
	return proof.Expr{}, t.unsupported("the operator "+op.String(), at)
}

func (t *translator) operand(op token.Token, e ast.Expr) (proof.Expr, error) {
	tv := t.src.info.Types[e]
	if tv.Value == nil || op != token.SHL && op != token.SHR {
		return t.scalar(e)
	}
	n, ok := integer(tv.Value)
	if !ok || !n.IsUint64() {
		return proof.Expr{}, t.unsupported("this shift count", e.Pos())
	}
	return proof.Const(basicTypes[types.Uint64], n), nil
}

func (t *translator) division(op proof.Op, at token.Pos, x, y proof.Expr) proof.Expr {
	if y.Op != proof.OpConst || y.Number.Sign() == 0 {
		t.panicIf(at, proof.Apply(proof.OpEq, proof.Bool, y, zero(y.Type)), divideByZero)
	}
	return proof.Apply(op, x.Type, x, y)
}

func (t *translator) shift(op token.Token, at token.Pos, x, count proof.Expr) proof.Expr {
	if count.Type.Signed {
		t.panicIf(at, proof.Apply(proof.OpLt, proof.Bool, count, zero(count.Type)), negativeShift)
	}
	kind := proof.OpShl
	if op == token.SHR {
		kind = proof.OpShr
	}
	return proof.Apply(kind, x.Type, x, count)
}
