package proof

import (
	"math/big"
	"slices"
)

func divide(t Term, args []bound, names scope) (bound, error) {
	a, b := args[0], args[1]
	if b.lo.Sign() == 0 && b.hi.Sign() == 0 {
		return bound{}, at(t, "it divides by zero")
	}
	if b.lo.Sign() <= 0 && b.hi.Sign() >= 0 {
		names.met.accesses = append(names.met.accesses, access{t.Text, misuse{divisor: t.Args[1].Text}, names.guards, names.bound, Apply(OpEq, Bool, b.expr, zeroOf(b.expr.Type))})
	}
	op, lo, hi := OpDiv, a.lo, a.hi
	if t.Op == "%" {
		op = OpRem
		most := plus(greater(new(big.Int).Abs(b.lo), new(big.Int).Abs(b.hi)), -1)
		lo, hi = greater(lo, new(big.Int).Neg(most)), lesser(hi, most)
	} else if b.lo.Sign() < 0 {
		lo, hi = lesser(lo, new(big.Int).Neg(hi)), greater(hi, new(big.Int).Neg(lo))
	}
	lo, hi = lesser(lo, new(big.Int)), greater(hi, new(big.Int))
	if own, shared := ownType(a.expr, b.expr); shared {
		return number(t, lo, hi, func(w Type) Expr { return divideAs(own, op, a.expr, b.expr, w) })
	}
	return exact(t, op, args, lo, hi)
}

func divideAs(own Type, op Op, a, b Expr, w Type) Expr {
	x, y := asOwn(a, own), asOwn(b, own)
	out := widen(Apply(op, own, x, y), w)
	least, _ := limits(own)
	if op == OpRem || !own.Signed || y.Op == OpConst && y.Number.Cmp(big.NewInt(-1)) != 0 {
		return out
	}
	wraps := Both(Apply(OpEq, Bool, x, Const(own, least)), Apply(OpEq, Bool, y, Const(own, big.NewInt(-1))))
	return Apply(OpChoose, w, wraps, Const(w, new(big.Int).Neg(least)), out)
}

func eachWay(e Expr, then func(Expr) Expr) Expr {
	way := func(e Expr) Expr { return e }
	if e.Op == OpConvert {
		to := e.Type
		way, e = func(e Expr) Expr { return widen(e, to) }, e.Args[0]
	}
	if e.Op != OpChoose {
		return then(way(e))
	}
	return Either(Both(e.Args[0], then(way(e.Args[1]))), Both(Not(e.Args[0]), then(way(e.Args[2]))))
}

func unwidened(e Expr) Expr {
	if e.Op == OpConvert && !e.Args[0].Type.IsBool() {
		return e.Args[0]
	}
	return e
}

func ownType(sides ...Expr) (own Type, shared bool) {
	for _, e := range sides {
		if e.Op == OpConst {
			continue
		}
		of := unwidened(e).Type
		if shared && of != own {
			return Type{}, false
		}
		own, shared = of, true
	}
	if !shared {
		return Type{}, false
	}
	least, most := limits(own)
	fits := func(n *big.Int) bool { return n.Cmp(least) >= 0 && n.Cmp(most) <= 0 }
	return own, !slices.ContainsFunc(sides, func(e Expr) bool { return e.Op == OpConst && !fits(e.Number) })
}

func asOwn(e Expr, own Type) Expr {
	if e.Op == OpConst {
		return Const(own, e.Number)
	}
	return unwidened(e)
}

func greater(a, b *big.Int) *big.Int {
	if a.Cmp(b) > 0 {
		return a
	}
	return b
}

func lesser(a, b *big.Int) *big.Int {
	if a.Cmp(b) < 0 {
		return a
	}
	return b
}
