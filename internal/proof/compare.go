package proof

import (
	"context"
	"fmt"
	"maps"
	"math/big"
	"slices"
	"strings"
)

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
	if err := q.checkOperators(ctx); err != nil {
		return Verdict{}, err
	}
	if err := q.checkRules(ctx); err != nil {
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
			return Verdict{}, fmt.Errorf("Z3 found no input that breaks %s, but %s does; %s", broken[0], given(q.function.Params, c.Values), ourMistake)
		}
	}
	return Verdict{Result: Proven, Cases: len(cases)}, nil
}

func (q *inquiry) run(ctx context.Context, cases []Case) ([]Outcome, error) {
	outcomes, err := q.runner.Run(ctx, q.name, cases)
	if err != nil {
		return nil, fmt.Errorf("the formula can't be compared with the compiled function: %w", err)
	}
	if len(outcomes) != len(cases) {
		return nil, fmt.Errorf("the formula can't be compared with the compiled function: it gave %d answers for %d inputs", len(outcomes), len(cases))
	}
	return outcomes, nil
}

func (q *inquiry) evaluate(ctx context.Context, cases []Case) ([]row, error) {
	t := Table{Inputs: q.function.Params, Definitions: slices.Clone(q.paths.definitions), Cases: cases}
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
	if !formula.equals(real) {
		return nil, fmt.Errorf("Proctor's formula and the compiled function disagree: for %s the formula gives %s, and the function gives %s; %s",
			given(q.function.Params, input.Values), q.told(input, formula), q.told(input, real), ourMistake)
	}
	values, where := named(q.function.Params, input.Values), given(q.function.Params, input.Values)
	allowed := true
	for i, rule := range q.requires {
		held, err := checkRule(rule, values, where, r.requires[i])
		if err != nil {
			return nil, err
		}
		allowed = allowed && held
	}
	var broken []string
	if real.Panic != "" {
		broken = append(broken, panicName(real.Panic))
	} else {
		maps.Copy(values, named(q.function.Results, real.Values))
		where += ", " + q.told(input, real)
		for i, rule := range q.ensures {
			held, err := checkRule(rule, values, where, !r.broken[i])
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
		told = append(told, q.told(input, o))
	}
	return Outcome{}, fmt.Errorf("Proctor's formula doesn't give one outcome: for %s it gives %s; %s", given(q.function.Params, input.Values), strings.Join(told, " and "), ourMistake)
}

func (q *inquiry) told(input Case, o Outcome) string {
	if o.Panic != "" {
		return panicName(o.Panic)
	}
	params, values := q.function.outcomes(), slices.Concat(input.Values, o.Values)
	told := allShown(params, values)[len(allShown(q.function.Params, input.Values)):]
	if len(told) == 0 {
		return "an ordinary return"
	}
	return strings.Join(told, ", ")
}

func (o Outcome) equals(other Outcome) bool {
	return o.Panic == other.Panic && slices.EqualFunc(o.Values, other.Values, func(a, b *big.Int) bool { return a.Cmp(b) == 0 })
}

func panicName(what string) string { return "a panic (" + what + ")" }
