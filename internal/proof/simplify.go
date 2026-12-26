package proof

import "math/big"

const (
	mostWritten = 256
	mostParts   = 1 << 19
)

type stores struct {
	memories map[string]Expr
	stopped  stopping
}

func simplify(e Expr, kept stores) Expr {
	switch {
	case len(e.Args) == 0 || kept.stopped.met():
		return e
	case e.Op == OpEvery && len(e.Args) == 2:
		return writtenCounts(e, kept)
	}
	e, constant := simplifiedArgs(e, kept)
	switch e.Op {
	case OpPut, OpCopy, OpFill:
		return e
	case OpCount:
		return writtenCount(e, kept)
	case OpItem:
		return itemOf(e, kept)
	case OpEvery:
		return writtenEvery(e, kept)
	}
	if constant {
		return folded(e)
	}
	return shorter(e)
}

func simplifiedArgs(e Expr, kept stores) (Expr, bool) {
	args, constant := make([]Expr, len(e.Args)), true
	for i, a := range e.Args {
		args[i] = simplify(a, kept)
		constant = constant && args[i].Op == OpConst
	}
	e.Args = args
	return e, constant
}

func folded(e Expr) Expr {
	numbers := make([]*big.Int, len(e.Args))
	for i, a := range e.Args {
		numbers[i] = a.Number
	}
	if value, defined, err := meaning(e, numbers); err == nil && defined {
		return Const(e.Type, value)
	}
	return e
}

func shorter(e Expr) Expr {
	a, b := e.Args[0], e.Args[len(e.Args)-1]
	switch e.Op {
	case OpAnd, OpOr:
		if e.Type.IsBool() {
			return shorterTruth(e, a, b)
		}
	case OpChoose:
		return shorterChoice(e)
	case OpEq, OpLe:
		if sameValue(a, b) {
			return Truth(true)
		}
	case OpAdd:
		if isZero(a) {
			return b
		}
		if isZero(b) {
			return a
		}
	case OpSub:
		if isZero(b) {
			return a
		}
	}
	return e
}

func isZero(e Expr) bool { return e.Op == OpConst && e.Number.Sign() == 0 }

func isTrue(e Expr) bool { return e.Op == OpConst && e.Number.Sign() != 0 }

func shorterTruth(e, a, b Expr) Expr {
	if a.Op == OpConst {
		a, b = b, a
	}
	switch {
	case sameValue(a, b):
		return a
	case b.Op != OpConst:
		return e
	case isTrue(b) == (e.Op == OpAnd):
		return a
	}
	return b
}

func shorterChoice(e Expr) Expr {
	switch {
	case isTrue(e.Args[0]) || sameValue(e.Args[1], e.Args[2]):
		return e.Args[1]
	case isZero(e.Args[0]):
		return e.Args[2]
	}
	return e
}

func itemOf(e Expr, kept stores) Expr {
	memory, at := e.Args[0], e.Args[1]
	for {
		changed := memory
		if memory.Op == OpVar {
			changed = kept.memories[memory.Name]
		}
		switch changed.Op {
		case OpPut:
			met, known := offsetWithin(at, changed.Args[1], numberOf(1))
			if known && met {
				return changed.Args[2]
			}
			if !known {
				return Apply(OpItem, e.Type, memory, at)
			}
		case OpFill:
			met, known := offsetWithin(at, changed.Args[1], changed.Args[2])
			if known && met {
				return changed.Args[3]
			}
			if !known {
				return Apply(OpItem, e.Type, memory, at)
			}
		case OpCopy:
			met, known := offsetWithin(at, changed.Args[1], changed.Args[4])
			if !known {
				return Apply(OpItem, e.Type, memory, at)
			}
			if met {
				by := simplify(Apply(OpSub, address, at, changed.Args[1]), stores{})
				memory, at = changed.Args[2], simplify(Apply(OpAdd, address, changed.Args[3], by), stores{})
				continue
			}
		default:
			return Apply(OpItem, e.Type, memory, at)
		}
		memory = changed.Args[0]
	}
}

func offsetWithin(at, from, count Expr) (inside, known bool) {
	base, i := offset(at)
	other, first := offset(from)
	if !sameValue(base, other) || count.Op != OpConst {
		return false, false
	}
	by := wrapped(new(big.Int).Sub(i, first), address)
	return by.Sign() >= 0 && by.Cmp(count.Number) < 0, true
}

func offset(e Expr) (base Expr, by *big.Int) {
	switch {
	case e.Op == OpConst:
		return numberOf(0), e.Number
	case e.Op == OpAdd && e.Args[1].Op == OpConst:
		base, by = offset(e.Args[0])
		return base, new(big.Int).Add(by, e.Args[1].Number)
	case e.Op == OpAdd && e.Args[0].Op == OpConst:
		base, by = offset(e.Args[1])
		return base, new(big.Int).Add(by, e.Args[0].Number)
	}
	return e, new(big.Int)
}

func numbersBetween(from, to Expr) ([]*big.Int, bool) {
	if from.Op != OpConst || to.Op != OpConst || new(big.Int).Sub(to.Number, from.Number).Cmp(big.NewInt(mostWritten)) > 0 {
		return nil, false
	}
	var out []*big.Int
	for n := from.Number; n.Cmp(to.Number) < 0; n = plus(n, 1) {
		out = append(out, n)
	}
	return out, true
}

func writtenEvery(e Expr, kept stores) Expr {
	bound, rule := e.Args[0], e.Args[3]
	numbers, ok := numbersBetween(e.Args[1], e.Args[2])
	switch {
	case isTrue(rule):
		return rule
	case !ok:
		return e
	}
	values := make([]Expr, len(numbers))
	for i, n := range numbers {
		values[i] = Const(bound.Type, n)
	}
	return allOf(e, rule, bound.Name, values, kept)
}

func (e Expr) parts() int {
	n := 1
	for _, a := range e.Args {
		n += a.parts()
	}
	return n
}

func allOf(e, rule Expr, name string, values []Expr, kept stores) Expr {
	if len(values)*rule.parts() > mostParts {
		return e
	}
	out := Truth(true)
	for _, v := range values {
		if kept.stopped.met() {
			return e
		}
		held := simplify(replaced(rule, name, v), kept)
		out = shorterTruth(Both(out, held), out, held)
	}
	return out
}

func writtenCounts(e Expr, kept stores) Expr {
	rule := e.Args[1]
	if rule.Op != OpEq || rule.Args[0].Op != OpCount || rule.Args[1].Op != OpCount {
		return e
	}
	var values []Expr
	for _, c := range rule.Args {
		numbers, ok := numbersBetween(numberOf(0), simplify(c.Args[2], kept))
		if !ok {
			return e
		}
		for _, n := range numbers {
			values = append(values, itemAt(c.Args[0], c.Args[1], Const(address, n)))
		}
	}
	return allOf(e, rule, e.Args[0].Name, values, kept)
}

func writtenCount(e Expr, kept stores) Expr {
	numbers, ok := numbersBetween(numberOf(0), e.Args[2])
	if !ok {
		return e
	}
	out := numberOf(0)
	for _, n := range numbers {
		same := Apply(OpEq, Bool, itemAt(e.Args[0], e.Args[1], Const(address, n)), e.Args[3])
		out = Apply(OpAdd, address, out, Apply(OpChoose, address, same, numberOf(1), numberOf(0)))
	}
	return simplify(out, kept)
}

func replaced(e Expr, name string, by Expr) Expr {
	if e.Op == OpVar && e.Name == name {
		return by
	}
	if len(e.Args) == 0 {
		return e
	}
	args := make([]Expr, len(e.Args))
	for i, a := range e.Args {
		args[i] = replaced(a, name, by)
	}
	e.Args = args
	return e
}
