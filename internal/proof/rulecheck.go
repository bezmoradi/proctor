package proof

import (
	"context"
	"fmt"
	"math/big"
	"slices"
)

func (q *inquiry) checkRules(ctx context.Context) error {
	all := slices.Concat(q.requires, q.ensures)
	free := Function{Params: q.function.outcomes()}
	cases := chooseCases(free, all)
	for _, r := range all {
		for _, level := range borders(r.expr) {
			a := q.solver.Find(ctx, Question{Inputs: free.Params, Conditions: append(assumptions(free.Params), level), Wanted: free.Params, Quick: true})
			if a.Found {
				cases = append(cases, a.Case)
			}
		}
	}
	return q.compareParts(ctx, partsOf(all), free, cases)
}

func partsOf(rules []rule) []Term {
	var out []Term
	var gather func(Term)
	gather = func(t Term) {
		if len(t.Args) > 0 {
			out = append(out, t)
		}
		for _, a := range t.Args {
			gather(a)
		}
	}
	for _, r := range rules {
		gather(r.term)
	}
	return out
}

func (q *inquiry) compareParts(ctx context.Context, parts []Term, free Function, cases []Case) error {
	t := Table{Inputs: free.Params, Cases: cases}
	for i, part := range parts {
		b, err := bind(part, scope{known: free.Params})
		if err != nil {
			return err
		}
		v := Variable{Name: fmt.Sprintf("part@%d", i), Type: b.expr.Type}
		t.Definitions = append(t.Definitions, Definition{v, b.expr})
		t.Wanted = append(t.Wanted, v)
	}
	table, err := q.table(ctx, t)
	if err != nil {
		return err
	}
	for n, c := range cases {
		values := withTruths(named(free.Params, c.Values))
		for i, part := range parts {
			exact, err := calculate(part, values)
			if err != nil {
				return fmt.Errorf("the rule %s can't be calculated: %w", part.Text, err)
			}
			if formula := amountOf(t.Wanted[i], table[n][i]); !formula.equals(exact) {
				return disagree(part.Text, given(free.Params, c.Values), formula, exact)
			}
		}
	}
	return nil
}

func disagree(text, input string, formula, exact amount) error {
	return fmt.Errorf("Proctor's formula for the rule %s and exact arithmetic disagree: for %s the formula says %s, and exact arithmetic says %s; %s", text, input, formula, exact, ourMistake)
}

func borders(e Expr) []Expr {
	var out []Expr
	switch e.Op {
	case OpEq, OpLt, OpLe:
		out = append(out, Apply(OpEq, Bool, e.Args...))
	}
	for _, a := range e.Args {
		out = append(out, borders(a)...)
	}
	return out
}

func (q *inquiry) table(ctx context.Context, t Table) ([][]*big.Int, error) {
	table, err := q.solver.Evaluate(ctx, t)
	if err != nil {
		return nil, fmt.Errorf("the formula's own values: %w", err)
	}
	if len(table) != len(t.Cases) {
		return nil, fmt.Errorf("the formula's own values: %d rows for %d inputs", len(table), len(t.Cases))
	}
	for _, values := range table {
		if len(values) != len(t.Wanted) {
			return nil, fmt.Errorf("the formula's own values: %d values where %d were asked", len(values), len(t.Wanted))
		}
	}
	return table, nil
}

func checkRule(r rule, values map[string]amount, input string, formula bool) (bool, error) {
	held, err := holds(r, values)
	if err != nil {
		return false, err
	}
	if held != formula {
		return false, disagree(r.text, input, amount{truth: formula}, amount{truth: held})
	}
	return held, nil
}
