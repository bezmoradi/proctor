package proof

import (
	"context"
	"math/big"
	"slices"
)

type reading func(Expr) (Expr, bool)

func wrongReadings() []reading {
	return []reading{
		otherSign(OpDiv), otherSign(OpRem), otherSign(OpLt, OpLe), otherSign(OpShr), otherSign(OpConvert),
		oneFurther, exchanged, wideShift, floored,
		numbersOff(1), numbersOff(-1), countsOff(1), countsOff(-1),
	}
}

func (q *inquiry) searchMistakes(ctx context.Context) [][]*big.Int {
	if fewInputs(q.function.Params) {
		return nil
	}
	found := q.searchEdges(ctx)
	for _, wrong := range wrongReadings() {
		for _, question := range q.misread(wrong) {
			if a := q.solver.Find(ctx, question); a.Found {
				found = append(found, a.Values)
			}
		}
	}
	return found
}

func (q *inquiry) searchEdges(ctx context.Context) [][]*big.Int {
	if found, searched := q.edges[q.name]; searched {
		return slices.Clip(found)
	}
	var found [][]*big.Int
	for _, e := range q.paths.edges {
		a := q.solver.Find(ctx, Question{Inputs: q.function.Params, Definitions: q.paths.definitions, Conditions: []Expr{e.taken}, Wanted: q.function.Params, Quick: true})
		if a.Found {
			found = append(found, a.Values)
		}
	}
	q.edges[q.name] = found
	return slices.Clip(found)
}

func (q *inquiry) misread(wrong reading) []Question {
	definitions, differs := slices.Clone(q.paths.definitions), false
	for i, d := range definitions {
		var changed bool
		definitions[i].Value, changed = reread(d.Value, wrong)
		differs = differs || changed
	}
	panics, breaks := Truth(false), Truth(false)
	for _, d := range q.doubts {
		reached, changed := reread(d.reached, wrong)
		differs = differs || changed
		if d.rule == nil {
			panics = Either(panics, reached)
		} else {
			breaks = Either(breaks, Both(reached, d.broken))
		}
	}
	if !differs {
		return nil
	}
	var out []Question
	for _, e := range []Expr{panics, breaks} {
		if e.Op != OpConst {
			out = append(out, Question{
				Inputs: q.function.Params, Definitions: definitions, Conditions: append(conditions(q.requires), e),
				Wanted: q.function.Params, Quick: true,
			})
		}
	}
	return out
}

func reread(e Expr, wrong reading) (Expr, bool) {
	args, differs := slices.Clone(e.Args), false
	for i, a := range e.Args {
		var changed bool
		args[i], changed = reread(a, wrong)
		differs = differs || changed
	}
	e.Args = args
	other, changed := wrong(e)
	return other, changed || differs
}

func otherSign(ops ...Op) reading {
	return func(e Expr) (Expr, bool) {
		if !slices.Contains(ops, e.Op) || e.Args[0].Type.IsBool() {
			return e, false
		}
		from := e.Args[0].Type
		to := Type{Bits: from.Bits, Signed: !from.Signed}
		args := slices.Clone(e.Args)
		args[0] = widen(args[0], to)
		switch e.Op {
		case OpConvert:
			if e.Type.Bits <= from.Bits {
				return e, false
			}
			return Apply(e.Op, e.Type, args...), true
		case OpShr:
			return widen(Apply(e.Op, to, args...), from), true
		}
		args[1] = widen(args[1], to)
		if e.Type.IsBool() {
			return Apply(e.Op, Bool, args...), true
		}
		return widen(Apply(e.Op, to, args...), from), true
	}
}

func oneFurther(e Expr) (Expr, bool) {
	switch e.Op {
	case OpLt:
		return Apply(OpLe, Bool, e.Args...), true
	case OpLe:
		return Apply(OpLt, Bool, e.Args...), true
	}
	return e, false
}

func exchanged(e Expr) (Expr, bool) {
	if e.Op != OpSub {
		return e, false
	}
	return Apply(OpSub, e.Type, e.Args[1], e.Args[0]), true
}

func wideShift(e Expr) (Expr, bool) {
	if e.Op != OpShl && e.Op != OpShr {
		return e, false
	}
	x, count := e.Args[0], e.Args[1]
	most := big.NewInt(int64(x.Type.Bits - 1))
	if _, hi := limits(count.Type); hi.Cmp(most) <= 0 || count.Op == OpConst && count.Number.Cmp(most) <= 0 {
		return e, false
	}
	gone := Const(x.Type, new(big.Int))
	if e.Op == OpShr && x.Type.Signed {
		gone = Apply(OpShr, x.Type, x, Const(count.Type, most))
	}
	return Apply(OpChoose, x.Type, Apply(OpLt, Bool, Const(count.Type, most), count), gone, e), true
}

func numbersOff(by int64) reading {
	return func(e Expr) (Expr, bool) {
		if e.Op == OpConst && !e.Type.IsBool() {
			return offBy(e, by), true
		}
		restored, _ := countsOff(-by)(e)
		return restored, false
	}
}

func countsOff(by int64) reading {
	return func(e Expr) (Expr, bool) {
		if e.Op != OpShl && e.Op != OpShr || e.Args[1].Op != OpConst {
			return e, false
		}
		return Apply(e.Op, e.Type, e.Args[0], offBy(e.Args[1], by)), true
	}
}

func offBy(e Expr, by int64) Expr { return Const(e.Type, wrapped(plus(e.Number, by), e.Type)) }

func floored(e Expr) (Expr, bool) {
	if e.Op != OpRem || !e.Type.Signed {
		return e, false
	}
	zero, y := Const(e.Type, new(big.Int)), e.Args[1]
	negative := func(x Expr) Expr { return Apply(OpLt, Bool, x, zero) }
	apart := Both(Not(Apply(OpEq, Bool, e, zero)), Not(Apply(OpEq, Bool, negative(e), negative(y))))
	return Apply(OpChoose, e.Type, apart, Apply(OpAdd, e.Type, e, y), e), true
}
