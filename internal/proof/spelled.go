package proof

import "math/big"

const (
	leastSpelled = -2
	mostSpelled  = 5
)

type speller struct {
	stores stores
	limits []Expr
}

func (s *speller) spell(e Expr) Expr {
	switch {
	case s.stores.stopped.met():
		return e
	case e.Op == OpEvery && len(e.Args) == 4:
		return s.every(e)
	case e.Op == OpEvery && len(e.Args) == 2:
		return s.counts(e)
	case e.Op == OpCount:
		return s.count(e)
	case len(e.Args) == 0:
		return e
	}
	args := make([]Expr, len(e.Args))
	for i, a := range e.Args {
		args[i] = s.spell(a)
	}
	e.Args = args
	return simplify(e, s.stores)
}

func (s *speller) every(e Expr) Expr {
	from, to, v := s.spell(e.Args[1]), s.spell(e.Args[2]), e.Args[0]
	constant := func(n int64) Expr { return Const(v.Type, big.NewInt(n)) }
	s.limit(Either(Apply(OpLe, Bool, to, from), Both(Apply(OpLe, Bool, constant(leastSpelled), from), Apply(OpLe, Bool, to, constant(mostSpelled)))))
	out := Truth(true)
	for n := int64(leastSpelled); n < mostSpelled; n++ {
		inside := simplify(Both(Apply(OpLe, Bool, from, constant(n)), Apply(OpLt, Bool, constant(n), to)), s.stores)
		if isZero(inside) {
			continue
		}
		held := simplify(Either(Not(inside), s.spell(simplify(replaced(e.Args[3], v.Name, constant(n)), s.stores))), s.stores)
		out = shorterTruth(Both(out, held), out, held)
	}
	return out
}

func (s *speller) limit(e Expr) {
	if e = simplify(e, s.stores); !isTrue(e) {
		s.limits = append(s.limits, e)
	}
}

func (s *speller) count(e Expr) Expr {
	length := s.spell(e.Args[2])
	s.limit(Apply(OpLe, Bool, length, numberOf(mostSpelled)))
	out := numberOf(0)
	for n := range int64(mostSpelled) {
		same := Both(Apply(OpLt, Bool, numberOf(n), length), Apply(OpEq, Bool, itemAt(e.Args[0], s.spell(e.Args[1]), numberOf(n)), s.spell(e.Args[3])))
		out = Apply(OpAdd, address, out, Apply(OpChoose, address, same, numberOf(1), numberOf(0)))
	}
	return simplify(out, s.stores)
}

func (s *speller) counts(e Expr) Expr {
	rule := e.Args[1]
	if rule.Op != OpEq || rule.Args[0].Op != OpCount || rule.Args[1].Op != OpCount {
		s.limits = append(s.limits, Truth(false))
		return e
	}
	out := Truth(true)
	for _, c := range rule.Args {
		length := s.spell(c.Args[2])
		for n := range int64(mostSpelled) {
			value := itemAt(c.Args[0], c.Args[1], numberOf(n))
			held := Either(Not(Apply(OpLt, Bool, numberOf(n), length)), s.spell(replaced(rule, e.Args[0].Name, value)))
			out = Both(out, held)
		}
	}
	return simplify(out, s.stores)
}
