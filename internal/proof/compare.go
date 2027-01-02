package proof

import (
	"context"
	"errors"
	"fmt"
	"math/big"
	"slices"
	"strings"
)

const comparing = "comparing the formula with the function"

const ourMistake = "this is a mistake in Proctor, so report it with the function and its rules"

type row struct {
	returned bool
	results  []*big.Int
	panics   []bool
	requires []bool
	broken   []bool
	sides    []bool
}

func (q *inquiry) compare(ctx context.Context) (Verdict, error) {
	q.doing, q.settled = comparing, q.meter.asked
	if err := q.checkOperators(ctx, q.expressions()); err != nil {
		return Verdict{}, err
	}
	if err := q.checkRules(ctx, chooseCases); err != nil {
		return Verdict{}, err
	}
	cases := chooseCases(q.function, slices.Concat(q.requires, q.ensures))
	rows, err := q.evaluate(ctx, cases)
	if err != nil {
		return Verdict{}, err
	}
	found, err := q.search(ctx, rows)
	if err != nil {
		return Verdict{}, err
	}
	found = append(found, q.searchMistakes(ctx)...)
	if len(found) > 0 {
		more, err := q.evaluate(ctx, found)
		if err != nil {
			return Verdict{}, err
		}
		cases, rows = append(cases, found...), append(rows, more...)
	}
	outcomes, err := q.run(ctx, cases)
	if err != nil {
		return Verdict{}, err
	}
	for i, c := range cases {
		broken, err := q.check(c, rows[i], outcomes[i])
		if err != nil {
			return Verdict{}, err
		}
		if len(broken) > 0 {
			return Verdict{}, fmt.Errorf("Z3 found no input that breaks %s, but %s does; %s", broken[0], q.function.shown(c), ourMistake)
		}
	}
	q.cases, q.outcomes = cases, outcomes
	return Verdict{Result: Proven, Cases: len(cases)}, nil
}

func (q *inquiry) run(ctx context.Context, cases []Case) ([]Outcome, error) {
	q.doing = "running the function to compare it with the formula"
	outcomes, err := q.meter.Run(ctx, q.name, q.function.runnable(cases))
	if err != nil {
		return nil, fmt.Errorf("the formula can't be compared with the %s: %w", q.function.real(), err)
	}
	if len(outcomes) != len(cases) {
		return nil, fmt.Errorf("the formula can't be compared with the %s: it gave %d answers for %d inputs", q.function.real(), len(outcomes), len(cases))
	}
	for i := range outcomes {
		if err := q.oneText(cases[i], &outcomes[i]); err != nil {
			return nil, err
		}
	}
	return outcomes, q.overflowsFirst(cases, outcomes)
}

func (q *inquiry) oneText(c Case, real *Outcome) error {
	if real.Panic == "" || !anyStep(q.function.Steps, func(s Step) bool { return s.Or == real.Panic }) {
		return nil
	}
	own, err := q.function.follow(q.stopped, c, mostRun, leastPick)
	if err != nil {
		return q.forInput(c, err)
	}
	if own.or == real.Panic {
		real.Panic = own.Panic
	}
	return nil
}

func (q *inquiry) evaluate(ctx context.Context, cases []Case) ([]row, error) {
	t := Table{Inputs: q.function.Params, Definitions: slices.Clone(q.paths.definitions), Cases: cases, Cells: middleCells}
	want := func(e Expr) {
		v := Variable{Name: fmt.Sprintf("wanted@%d", len(t.Definitions)), Type: e.Type}
		t.Definitions = append(t.Definitions, Definition{v, e})
		t.Wanted = append(t.Wanted, v)
	}
	want(q.paths.returned)
	for _, r := range q.paths.results {
		want(r)
	}
	for _, r := range q.requires {
		want(r.expr)
	}
	for _, d := range q.doubts {
		if d.rule == nil {
			want(d.reached)
		} else {
			want(d.broken)
		}
	}
	for _, s := range q.paths.sides {
		want(s.taken)
	}
	table, err := q.table(ctx, t)
	if err != nil {
		return nil, err
	}
	if t.Whole = q.whole; t.Whole {
		whole, err := q.table(ctx, t)
		if err != nil {
			return nil, err
		}
		for i, values := range table {
			if !slices.EqualFunc(values, whole[i], func(a, b *big.Int) bool { return a.Cmp(b) == 0 }) {
				return nil, fmt.Errorf("Z3 is told other values in whole numbers than in bits for %s; %s", q.function.shown(cases[i]), ourMistake)
			}
		}
	}
	rows := make([]row, len(table))
	for i, values := range table {
		rows[i] = q.row(values)
	}
	return rows, nil
}

func (q *inquiry) row(values []*big.Int) row {
	next := func() *big.Int {
		v := values[0]
		values = values[1:]
		return v
	}
	truth := func() bool { return next().Sign() != 0 }
	r := row{returned: truth()}
	for range q.paths.results {
		r.results = append(r.results, next())
	}
	for range q.requires {
		r.requires = append(r.requires, truth())
	}
	for _, d := range q.doubts {
		if d.rule == nil {
			r.panics = append(r.panics, truth())
		} else {
			r.broken = append(r.broken, truth())
		}
	}
	for range q.paths.sides {
		r.sides = append(r.sides, truth())
	}
	return r
}

func (q *inquiry) check(input Case, r row, real Outcome) ([]string, error) {
	formula, err := q.formulaOutcome(input, r)
	if err != nil {
		return nil, err
	}
	if !formula.equals(real, q.function, input) {
		return nil, q.function.disagree("Proctor's formula", "", "the formula gives", input, q.function.toldResults(input, formula), q.function.toldResults(input, real))
	}
	own, err := q.function.follow(q.stopped, input, mostRun, leastPick)
	if err != nil {
		return nil, q.forInput(input, err)
	}
	if err := q.function.sameWatched(input, own.Outcome, real); err != nil {
		return nil, err
	}
	values, err := q.function.givenAmounts(input)
	if err != nil {
		return nil, err
	}
	where := q.function.shown(input)
	allowed := true
	for i, rule := range q.requires {
		held, err := checkRule(rule, values, where, r.requires[i], middleCells)
		if err != nil {
			return nil, err
		}
		allowed = allowed && held
	}
	var broken []string
	switch {
	case real.Panic != "" && q.pastPanics && !isOverflow(real.Panic):
	case real.Panic != "":
		broken = append(broken, panicName(real.Panic))
	default:
		if values, err = q.function.allAmounts(input, real.Seen); err != nil {
			return nil, err
		}
		where += ", " + q.function.toldResults(input, real)
		for i, rule := range q.ensures {
			held, err := checkRule(rule, values, where, !r.broken[i], middleCells)
			if !allowed && errors.Is(err, errTooMuch) {
				continue
			}
			if err != nil {
				return nil, err
			}
			if !held {
				broken = append(broken, rule.text)
			}
		}
	}
	if !allowed {
		return nil, nil
	}
	return broken, nil
}

func (q *inquiry) formulaOutcome(input Case, r row) (Outcome, error) {
	var all []Outcome
	i := 0
	for _, d := range q.doubts {
		if d.rule != nil {
			continue
		}
		if r.panics[i] {
			all = append(all, Outcome{Panic: d.panics})
		}
		i++
	}
	if r.returned {
		all = append(all, Outcome{Values: r.results})
	}
	if len(all) == 1 {
		return all[0], nil
	}
	told := []string{"nothing"}
	if len(all) > 0 {
		told = nil
	}
	for _, o := range all {
		told = append(told, q.function.toldResults(input, o))
	}
	return Outcome{}, fmt.Errorf("Proctor's formula doesn't give one outcome: for %s it gives %s; %s", q.function.shown(input), strings.Join(told, " and "), ourMistake)
}

func (o Outcome) equals(other Outcome, f Function, c Case) bool {
	return o.Panic == other.Panic && (o.Panic != "" || o.Seen.equals(other.Seen, f.sees(c), f.Results, nil, 0))
}

func panicName(what string) string {
	if isOverflow(what) {
		return what
	}
	return "a panic (" + what + ")"
}
