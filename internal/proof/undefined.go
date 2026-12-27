package proof

import (
	"context"
	"errors"
	"fmt"
	"slices"
)

const (
	byZero     = "divides by zero"
	byNegative = "shifts by a negative count"
	ofNone     = "picks a number from a range that holds none"
)

type denied struct {
	name string
	is   bool
}

type gap struct {
	when Expr
	what string
}

func (e Expr) reaches(i int, when Expr) Expr {
	truths := e.Type.IsBool()
	switch {
	case i == 0:
		return when
	case e.Op == OpEvery && i == 3:
		return Not(Apply(OpEvery, Bool, e.Args[0], e.Args[1], e.Args[2], Not(when)))
	case e.Op == OpChoose && i == 1, e.Op == OpAnd && truths:
		return Both(e.Args[0], when)
	case e.Op == OpChoose, e.Op == OpOr && truths:
		return Both(Not(e.Args[0]), when)
	}
	return when
}

func gapsIn(e Expr) []gap {
	var out []gap
	for i, a := range e.Args {
		for _, g := range gapsIn(a) {
			out = append(out, gap{e.reaches(i, g.when), g.what})
		}
	}
	switch e.Op {
	case OpDiv, OpRem:
		return gapOf(out, OpEq, e.Args[1], byZero)
	case OpShl, OpShr:
		return gapOf(out, OpLt, e.Args[1], byNegative)
	}
	return out
}

func gapOf(out []gap, op Op, by Expr, what string) []gap {
	when := Apply(op, Bool, by, zeroOf(by.Type))
	if by.Op == OpConst {
		when = folded(when)
	}
	if isZero(when) || op == OpLt && !by.Type.Signed {
		return out
	}
	return append(out, gap{when, what})
}

func (w *walker) findGaps(e Expr, st state, at Place) {
	for _, g := range gapsIn(e) {
		w.addGap(g, st, at)
	}
}

func (w *walker) addGap(g gap, st state, at Place) {
	if w.fold {
		g.when = simplify(g.when, w.stores)
	}
	if w.excluded(g.when, *st.live) {
		return
	}
	if reached := w.name("undefined", Both(*st.live, g.when)); !isZero(reached) {
		w.gaps = append(w.gaps, panicPoint{reached, g.what, "", at, st.loop, len(w.assumed)})
	}
}

func (w *walker) excluded(e, live Expr) bool {
	if e.Op == OpAnd && e.Type.IsBool() {
		return w.excluded(e.Args[0], live) || w.excluded(e.Args[1], live)
	}
	return isZero(e) || w.follows(live, true, e, map[denied]bool{})
}

func (w *walker) follows(known Expr, is bool, not Expr, met map[denied]bool) bool {
	if !is && sameExpr(known, not) {
		return true
	}
	either := func() bool { return w.follows(known.Args[0], is, not, met) || w.follows(known.Args[1], is, not, met) }
	switch {
	case known.Op == OpVar:
		if met[denied{known.Name, is}] {
			return false
		}
		met[denied{known.Name, is}] = true
		at := slices.IndexFunc(w.definitions, func(d Definition) bool { return d.Variable.Name == known.Name })
		return at >= 0 && w.follows(w.definitions[at].Value, is, not, met)
	case known.Op == OpNot:
		return w.follows(known.Args[0], !is, not, met)
	case known.Op == OpAnd && is, known.Op == OpOr && !is:
		return known.Type.IsBool() && either()
	}
	return false
}

func sameExpr(a, b Expr) bool {
	if a.Op == OpConst || a.Op == OpVar {
		return sameValue(a, b)
	}
	return a.Op == b.Op && a.Type == b.Type && slices.EqualFunc(a.Args, b.Args, sameExpr)
}

func (x panicPoint) gapDoubt() doubt {
	what := fmt.Sprintf("it %s, at %s", x.what, x.place)
	return doubt{breaks: what, asks: "whether " + what, reached: x.reached}
}

func undefinedAs(what string) error {
	return &flaw{error: fmt.Errorf("the translated function %s, and doesn't say what happens then", what), advice: noOutcome}
}

func undefined(e Expr) error {
	if e.Op == OpDiv || e.Op == OpRem {
		return undefinedAs(byZero)
	}
	return undefinedAs(byNegative)
}

func (q *inquiry) closeGaps(ctx context.Context) error {
	for _, x := range q.paths.gaps {
		d := x.gapDoubt()
		q.doing = "finding out " + d.asks
		a, err := q.findPlain(ctx, d)
		switch {
		case err != nil:
			return err
		case a.Undecided != "":
			return d.undecided(a)
		case a.Found:
			return q.forInput(a.Case, placed(x.place, undefinedAs(x.what)))
		}
	}
	return nil
}

func (v *view) gapDoubts() []doubt { return merged(v.gaps, panicPoint.gapDoubt) }

type inputError struct {
	input string
	err   error
}

func (e *inputError) Error() string { return fmt.Sprintf("for %s: %v", e.input, e.err) }

func (e *inputError) Unwrap() error { return e.err }

func (q *inquiry) forInput(c Case, err error) error {
	if _, already := errors.AsType[*inputError](err); already {
		return err
	}
	return &inputError{q.function.shown(c), err}
}
