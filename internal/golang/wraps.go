package golang

import (
	"fmt"
	"go/ast"
	"go/token"
	"math/big"

	"proctor/internal/proof"
)

var wrappingOperators = map[token.Token]proof.Op{
	token.ADD: proof.OpAdd, token.SUB: proof.OpSub, token.MUL: proof.OpMul, token.QUO: proof.OpDiv,
}

type numberRange struct{ least, most *big.Int }

func rangeOf(t proof.Type) numberRange {
	size := new(big.Int).Lsh(big.NewInt(1), uint(t.Bits))
	if t.Signed {
		half := new(big.Int).Rsh(size, 1)
		return numberRange{new(big.Int).Neg(half), new(big.Int).Sub(half, big.NewInt(1))}
	}
	return numberRange{new(big.Int), new(big.Int).Sub(size, big.NewInt(1))}
}

func (r numberRange) holds(n *big.Int) bool { return n.Cmp(r.least) >= 0 && n.Cmp(r.most) <= 0 }

func valuesOf(e proof.Expr) numberRange {
	switch {
	case e.Op == proof.OpConst:
		return numberRange{e.Number, e.Number}
	case e.Op == proof.OpConvert && !e.Args[0].Type.IsBool():
		if inner := rangeOf(e.Args[0].Type); rangeOf(e.Type).holds(inner.least) && rangeOf(e.Type).holds(inner.most) {
			return inner
		}
	}
	return rangeOf(e.Type)
}

func (t *translator) mayWrap(op proof.Op, whole ast.Node, at token.Pos, x, y proof.Expr) {
	outside, possible := wrapping(op, x, y)
	if !possible {
		return
	}
	text := t.src.line(whole.Pos(), whole.End())
	of := whole
	if s, ok := whole.(*ast.AssignStmt); ok {
		of = s.Lhs[0]
	}
	if s, ok := whole.(*ast.IncDecStmt); ok {
		of = s.X
	}
	t.steps = append(t.steps, proof.Step{
		Kind: proof.StepWraps, Place: t.src.place(at), Condition: outside,
		What: fmt.Sprintf("%s leaves the range of %s", text, t.src.typeName(t.src.info.TypeOf(of.(ast.Expr)))),
	})
}

func wrapping(op proof.Op, x, y proof.Expr) (outside proof.Expr, possible bool) {
	of, zero := x.Type, new(big.Int)
	if op == proof.OpDiv {
		return overflowingDivision(x, y)
	}
	a, b, whole := valuesOf(x), valuesOf(y), rangeOf(of)
	calculate := map[proof.Op]func(p, q *big.Int) *big.Int{
		proof.OpAdd: func(p, q *big.Int) *big.Int { return new(big.Int).Add(p, q) },
		proof.OpSub: func(p, q *big.Int) *big.Int { return new(big.Int).Sub(p, q) },
		proof.OpMul: func(p, q *big.Int) *big.Int { return new(big.Int).Mul(p, q) },
	}[op]
	possible = false
	for _, p := range []*big.Int{a.least, a.most} {
		for _, q := range []*big.Int{b.least, b.most} {
			possible = possible || !whole.holds(calculate(p, q))
		}
	}
	if !possible {
		return proof.Expr{}, false
	}
	bits := of.Bits + 2
	if op == proof.OpMul {
		if x.Op == proof.OpConst {
			x, y = y, x
		}
		if y.Op == proof.OpConst && y.Number.Cmp(zero) != 0 {
			return beyondQuotients(x, y.Number, whole), true
		}
		bits = 2 * (of.Bits + 1)
	}
	wide := proof.Type{Bits: bits, Signed: true}
	widened := func(e proof.Expr) proof.Expr { return proof.Apply(proof.OpConvert, wide, e) }
	exact := proof.Apply(op, wide, widened(x), widened(y))
	return proof.Either(proof.Apply(proof.OpLt, proof.Bool, exact, proof.Const(wide, whole.least)), proof.Apply(proof.OpLt, proof.Bool, proof.Const(wide, whole.most), exact)), true
}

func beyondQuotients(x proof.Expr, by *big.Int, whole numberRange) proof.Expr {
	low, high := new(big.Int).Quo(whole.least, by), new(big.Int).Quo(whole.most, by)
	if by.Sign() < 0 {
		low, high = high, low
	}
	var sides []proof.Expr
	if low.Cmp(whole.least) > 0 {
		sides = append(sides, proof.Apply(proof.OpLt, proof.Bool, x, proof.Const(x.Type, low)))
	}
	if high.Cmp(whole.most) < 0 {
		sides = append(sides, proof.Apply(proof.OpLt, proof.Bool, proof.Const(x.Type, high), x))
	}
	if len(sides) == 2 {
		return proof.Either(sides[0], sides[1])
	}
	return sides[0]
}

func overflowingDivision(x, y proof.Expr) (outside proof.Expr, possible bool) {
	least, back := valuesOf(x), valuesOf(y)
	minusOne := big.NewInt(-1)
	if !x.Type.Signed || !back.holds(minusOne) || !least.holds(rangeOf(x.Type).least) {
		return proof.Expr{}, false
	}
	is := func(e proof.Expr, n *big.Int) proof.Expr {
		return proof.Apply(proof.OpEq, proof.Bool, e, proof.Const(e.Type, n))
	}
	return proof.Both(is(x, rangeOf(x.Type).least), is(y, minusOne)), true
}
