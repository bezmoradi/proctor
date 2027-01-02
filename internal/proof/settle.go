package proof

import (
	"context"
	"fmt"
	"slices"
)

const mostFactors = 2

type inquiry struct {
	*Engine
	name              string
	function          Function
	paths             paths
	requires, ensures []rule
	beside            []string
	doubts            []doubt
	studies           []*study
	kept              int
	plans             map[int]*plan
	pastPanics        bool
	followed          bool
	turned            bool
	whole             bool
	stopped           stopping
	views             []*view
	byRule            *view
	ruled             bool
	settled           int64
	cases             []Case
	outcomes          []Outcome
	samples           []sample
	free              *anyResult
}

func (q *inquiry) settle(ctx context.Context) (Verdict, error) {
	if err := q.raiseDoubts(); err != nil {
		return Verdict{}, err
	}
	if err := q.closeGaps(ctx); err != nil {
		return Verdict{}, err
	}
	var undecided error
	for _, d := range q.doubts {
		if d.isPanic() && q.pastPanics {
			continue
		}
		q.doing = "finding out " + d.asks
		a, err := q.findPlain(ctx, d)
		if err != nil {
			return Verdict{}, err
		}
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

func (q *inquiry) findPlain(ctx context.Context, d doubt) (Answer, error) {
	question := q.question(d)
	a := q.meter.Find(ctx, question)
	if a.Undecided == "" || ctx.Err() != nil || question.factors() > mostFactors {
		return a, nil
	}
	if err := q.checkOperatorsIn(ctx, q.expressions(), true); err != nil {
		return Answer{}, err
	}
	question.Whole = true
	whole := q.meter.Find(ctx, question)
	if whole.Undecided != "" {
		return a, nil
	}
	q.whole = true
	return whole, nil
}

func (q Question) factors() int {
	defined := map[string]int{}
	var of func(e Expr) int
	of = func(e Expr) int {
		if e.Op == OpVar {
			if n, ok := defined[e.Name]; ok {
				return n
			}
			return 1
		}
		most, all := 0, 0
		for _, a := range e.Args {
			n := of(a)
			most, all = max(most, n), all+n
		}
		if e.Op == OpMul || e.Op == OpDiv || e.Op == OpRem {
			return min(all, mostFactors+1)
		}
		return most
	}
	out := 0
	for _, d := range q.Definitions {
		defined[d.Variable.Name] = of(d.Value)
		out = max(out, defined[d.Variable.Name])
	}
	for _, c := range q.Conditions {
		out = max(out, of(c))
	}
	return out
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
		return flawed("the translated function neither returns nor panics")
	}
	return nil
}

func panicAt(what, or string, at Place) string {
	if isOverflow(what) {
		return fmt.Sprintf("%s, at %s", what, at)
	}
	return fmt.Sprintf("it panics: %s, at %s", panicText(what, or), at)
}

func panicText(what, or string) string {
	if or == "" {
		return what
	}
	return fmt.Sprintf("%s (or %s, as the build has it)", what, or)
}

func (x panicPoint) doubt() doubt {
	asks := fmt.Sprintf("whether it panics (%s, at %s)", panicText(x.what, x.or), x.place)
	if isOverflow(x.what) {
		asks = "whether it breaks " + panicAt(x.what, x.or, x.place)
	}
	return doubt{breaks: panicAt(x.what, x.or, x.place), asks: asks, panics: x.what, reached: x.reached}
}

func merged(points []panicPoint, doubtOf func(panicPoint) doubt) []doubt {
	var out []doubt
	for _, x := range points {
		d := doubtOf(x)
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

func (d doubt) unshown() error {
	return fmt.Errorf("%s: Z3 found that an input does this, but none that Proctor can show and run; let requires allow fewer inputs", d.asks)
}

func (d doubt) tooLong() error {
	return fmt.Errorf("%s: only an input with more than %d items and bytes in its lists and texts does this, too long for Proctor to show and run; let requires limit the lengths, as len(x) <= 1000 does", d.asks, mostCells)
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
		Conditions: wanted, Wanted: q.function.Params,
	}
}

func (q *inquiry) confirm(ctx context.Context, d doubt, input Case) (Verdict, error) {
	cases := []Case{input}
	if bare, differs := q.function.bare(input); differs {
		cases = []Case{bare, input}
	}
	rows, err := q.evaluate(ctx, cases)
	if err != nil {
		return Verdict{}, err
	}
	outcomes, err := q.run(ctx, cases)
	if err != nil {
		return Verdict{}, err
	}
	at, broken := 0, []string(nil)
	for i, c := range cases {
		if broken, err = q.check(c, rows[i], outcomes[i]); err != nil {
			return Verdict{}, err
		}
		if at = i; slices.Contains(broken, d.name()) {
			break
		}
	}
	input = cases[at]
	if !slices.Contains(broken, d.name()) {
		return Verdict{}, fmt.Errorf("Z3 found that %s breaks %s, but the function's own answer (%s) doesn't by exact arithmetic; %s", q.function.shown(input), d.name(), q.function.toldResults(input, outcomes[at]), ourMistake)
	}
	v := Verdict{Result: Broken, Breaks: d.breaks, Panics: d.isPanic(), Input: q.function.shownGiven(input)}
	if d.rule != nil {
		v.Gives = q.function.toldResults(input, outcomes[at])
	}
	return v, nil
}

func (d doubt) name() string {
	if d.rule != nil {
		return d.rule.text
	}
	return panicName(d.panics)
}
