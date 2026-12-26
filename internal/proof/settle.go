package proof

import (
	"context"
	"errors"
	"fmt"
	"slices"
)

type inquiry struct {
	*Engine
	name              string
	function          Function
	paths             paths
	requires, ensures []rule
	doubts            []doubt
	studies           []*study
	plans             map[int]*plan
	turned            bool
}

func (q *inquiry) settle(ctx context.Context) (Verdict, error) {
	if err := q.raiseDoubts(); err != nil {
		return Verdict{}, err
	}
	var undecided error
	for _, d := range q.doubts {
		a := q.solver.Find(ctx, q.question(d))
		switch {
		case a.Undecided != "":
			if undecided == nil {
				undecided = d.undecided(a)
			}
		case a.Found:
			return q.confirm(ctx, d, a.Case)
		}
	}
	if undecided != nil {
		return Verdict{}, undecided
	}
	return q.compare(ctx)
}

func (q *inquiry) raiseDoubts() error {
	for _, x := range q.paths.panics {
		q.doubts = append(q.doubts, x.doubt())
	}
	if q.returns() {
		values := map[string]Expr{}
		for _, v := range q.function.Params {
			values[v.Name] = Read(v)
		}
		for i, v := range q.function.Results {
			values[v.Name] = q.paths.results[i]
		}
		for i := range q.ensures {
			r := &q.ensures[i]
			held, err := resolve(r.expr, values)
			if err != nil {
				return err
			}
			q.doubts = append(q.doubts, ruleDoubt(r, q.paths.returned, held))
		}
	}
	if len(q.doubts) == 0 {
		return errors.New("the translated function neither returns nor panics")
	}
	return nil
}

func panicAt(what string, at Place) string { return fmt.Sprintf("it panics: %s, at %s", what, at) }

func (x panicPoint) doubt() doubt {
	return doubt{breaks: panicAt(x.what, x.place), asks: fmt.Sprintf("whether it panics (%s, at %s)", x.what, x.place), panics: x.what, reached: x.reached}
}

func panicDoubts(points []panicPoint) []doubt {
	var out []doubt
	for _, x := range points {
		d := x.doubt()
		if i := slices.IndexFunc(out, d.same); i >= 0 {
			out[i].reached = Either(out[i].reached, x.reached)
			continue
		}
		out = append(out, d)
	}
	return out
}

func ruleDoubt(r *rule, returned, held Expr) doubt {
	broken := Not(held)
	if held.Op == OpConst {
		broken = folded(broken)
	}
	return doubt{breaks: r.text, asks: fmt.Sprintf("whether %s holds", r.text), reached: returned, rule: r, broken: broken}
}

func (d doubt) undecided(a Answer) error { return fmt.Errorf("%s: %s", d.asks, a.Undecided) }

func (q *inquiry) returns() bool {
	return q.paths.returned.Op != OpConst || q.paths.returned.Number.Sign() != 0
}

func (q *inquiry) question(d doubt) Question {
	out := q.ask(append(conditions(q.requires), d.reached)...)
	if d.rule != nil {
		out.Conditions = append(out.Conditions, d.broken)
	}
	return out
}

func (q *inquiry) ask(wanted ...Expr) Question {
	return Question{
		Inputs: q.function.Params, Definitions: q.paths.definitions,
		Conditions: append(assumptions(q.function.Params), wanted...), Wanted: q.function.Params,
	}
}

func (q *inquiry) confirm(ctx context.Context, d doubt, input Case) (Verdict, error) {
	cases := []Case{input}
	rows, err := q.evaluate(ctx, cases)
	if err != nil {
		return Verdict{}, err
	}
	outcomes, err := q.run(ctx, cases)
	if err != nil {
		return Verdict{}, err
	}
	broken, err := q.check(input, rows[0], outcomes[0])
	if err != nil {
		return Verdict{}, err
	}
	if !slices.Contains(broken, d.name()) {
		return Verdict{}, fmt.Errorf("Z3 found that %s breaks %s, but the function's own answer (%s) doesn't by exact arithmetic; %s", q.function.shown(input), d.name(), q.function.toldResults(input, outcomes[0]), ourMistake)
	}
	v := Verdict{Result: Broken, Breaks: d.breaks, Input: q.function.shownGiven(input)}
	if d.rule != nil {
		v.Gives = q.function.toldResults(input, outcomes[0])
	}
	return v, nil
}

func (d doubt) name() string {
	if d.rule != nil {
		return d.rule.text
	}
	return panicName(d.panics)
}
