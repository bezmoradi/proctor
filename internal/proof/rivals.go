package proof

import (
	"context"
	"fmt"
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

func (q *inquiry) searchMistakes(ctx context.Context) []Case {
	if fewInputs(q.function.Params) {
		return nil
	}
	found := q.searchEdges(ctx)
	for _, wrong := range wrongReadings() {
		for _, question := range q.misread(wrong) {
			if a := q.meter.Find(ctx, question); a.Found {
				found = append(found, a.Case)
			}
		}
	}
	return found
}

func (q *inquiry) searchEdges(ctx context.Context) []Case {
	if found, searched := q.edges[q.name]; searched {
		return slices.Clip(found)
	}
	var found []Case
	lasting := true
	for _, e := range q.paths.edges {
		ask := q.ask(e.taken)
		ask.Quick = true
		a := q.meter.Find(ctx, ask)
		if a.Found {
			found = append(found, a.Case)
		}
		lasting = lasting && !a.Hung && !a.Scarce
	}
	if lasting && ctx.Err() == nil {
		q.edges[q.name] = found
	}
	return slices.Clip(found)
}

func (q *inquiry) misread(wrong reading) []Question {
	definitions, goals := misread(wrong, q.paths.definitions, q.doubts)
	var out []Question
	for _, g := range goals {
		ask := q.ask(append(conditions(q.requires), g)...)
		ask.Definitions, ask.Quick = definitions, true
		out = append(out, ask)
	}
	return out
}

func misread(wrong reading, definitions []Definition, doubts []doubt) ([]Definition, []Expr) {
	r := rereader{wrong: wrong}
	for _, d := range definitions {
		d.Value = r.reread(d.Value)
		r.definitions = append(r.definitions, d)
	}
	panics, breaks := Truth(false), Truth(false)
	for _, d := range doubts {
		reached := r.reread(d.reached)
		switch {
		case d.access != nil:
		case d.rule == nil:
			panics = Either(panics, reached)
		default:
			breaks = Either(breaks, Both(reached, d.broken))
		}
	}
	if !r.differs {
		return nil, nil
	}
	return r.definitions, slices.DeleteFunc([]Expr{panics, breaks}, func(e Expr) bool { return e.Op == OpConst })
}

type rereader struct {
	wrong       reading
	definitions []Definition
	differs     bool
}

func (r *rereader) reread(e Expr) Expr {
	args := make([]Expr, len(e.Args))
	for i, a := range e.Args {
		args[i] = r.reread(a)
	}
	e.Args = args
	other, changed := r.wrong(e)
	if !changed {
		return other
	}
	r.differs = true
	if len(other.Args) == 0 {
		return other
	}
	v := Variable{Name: fmt.Sprintf("misread@%d", len(r.definitions)), Type: other.Type}
	r.definitions = append(r.definitions, Definition{v, other})
	return Read(v)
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
