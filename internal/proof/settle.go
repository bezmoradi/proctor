package proof

import (
	"context"
	"errors"
	"fmt"
	"math/big"
	"slices"
)

type inquiry struct {
	*Engine
	name              string
	function          Function
	paths             paths
	requires, ensures []rule
	doubts            []doubt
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
				undecided = fmt.Errorf("%s: %s", d.asks, a.Undecided)
			}
		case a.Found:
			return q.confirm(ctx, d, a.Values)
		}
	}
	if undecided != nil {
		return Verdict{}, undecided
	}
	return q.compare(ctx)
}

func (q *inquiry) raiseDoubts() error {
	for _, x := range q.paths.panics {
		q.doubts = append(q.doubts, doubt{
			breaks: fmt.Sprintf("it panics: %s, at %s", x.what, x.place), asks: fmt.Sprintf("whether it panics (%s, at %s)", x.what, x.place),
			panics: x.what, reached: x.reached,
		})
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
			q.doubts = append(q.doubts, doubt{breaks: r.text, asks: fmt.Sprintf("whether %s holds", r.text), reached: q.paths.returned, rule: r, broken: Not(held)})
		}
	}
	if len(q.doubts) == 0 {
		return errors.New("the translated function neither returns nor panics")
	}
	return nil
}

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

func (q *inquiry) confirm(ctx context.Context, d doubt, input []*big.Int) (Verdict, error) {
	cases := [][]*big.Int{input}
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
		return Verdict{}, fmt.Errorf("Z3 found that %s breaks %s, but the function's own answer (%s) doesn't by exact arithmetic; %s", given(q.function.Params, input), d.name(), q.told(input, outcomes[0]), ourMistake)
	}
	v := Verdict{Result: Broken, Breaks: d.breaks, Input: inputOf(q.function.Params, input)}
	if d.rule != nil {
		v.Gives = q.told(input, outcomes[0])
	}
	return v, nil
}

func (d doubt) name() string {
	if d.rule != nil {
		return d.rule.text
	}
	return panicName(d.panics)
}
