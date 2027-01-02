package proof

import (
	"context"
	"errors"
	"fmt"
	"math/big"
	"slices"
)

func (q *inquiry) checkRules(ctx context.Context, choose func(Function, []rule) []Case) error {
	all := slices.Concat(q.requires, q.ensures)
	free := q.function.free()
	cases := choose(free, all)
	if len(free.Memories) > 0 {
		cases = slices.DeleteFunc(cases, func(c Case) bool { return c.cells() > fewCells })
		return q.compareParts(ctx, partsOf(all), free, cases)
	}
	for _, r := range all {
		for _, level := range borders(r.expr) {
			a := q.meter.Find(ctx, Question{Inputs: free.Params, Conditions: []Expr{level}, Wanted: free.Params, Quick: true})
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
		switch t.Op {
		case "field", "text":
			return
		case "every", "some":
			gather(t.Args[1])
			gather(t.Args[2])
			return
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
	t := Table{Inputs: free.inputs(), Memories: free.Memories}
	for _, c := range cases {
		t.Cells = max(t.Cells, int(c.cells()))
	}
	if len(free.Memories) == 0 {
		t.Cells = middleCells
	}
	for _, c := range cases {
		t.Cases = append(t.Cases, free.padded(c, t.Cells))
	}
	var asked []Term
	shared := newSharing()
	for i, part := range slices.Backward(parts) {
		names := free.before()
		names.where, names.met = fmt.Sprintf("part %d", i), &met{}
		b, err := bind(part, names)
		if err != nil {
			return err
		}
		if kind := b.kind(); kind == truthKind || kind == numberKind || kind == nilableKind {
			asked = append(asked, part)
			shared.want(&t, b.expr)
		}
	}
	table, err := q.table(ctx, t)
	if err != nil {
		return err
	}
	for n, c := range cases {
		if err := q.stopped(); err != nil {
			return err
		}
		names, err := free.givenAmounts(c)
		if err != nil {
			return err
		}
		for i, part := range asked {
			vs := known(names)
			exact, err := vs.calculate(part)
			if _, misused := errors.AsType[*misuseError](err); misused || errors.Is(err, errTooMuch) || *vs.reach > int64(t.Cells) {
				continue
			}
			if err != nil {
				return fmt.Errorf("the rule %s can't be calculated: %w", part.Text, err)
			}
			if formula := amountOf(t.Wanted[i], table[n][i]); !formula.equals(exact) {
				return disagree(part.Text, free.shown(c), formula, exact)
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
	table, err := q.meter.Evaluate(ctx, t)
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

func checkRule(r rule, values map[string]amount, input string, formula bool, cells int64) (bool, error) {
	held, reach, err := measured(r, values)
	if err != nil {
		return false, err
	}
	if held != formula && reach <= cells {
		return false, disagree(r.text, input, amount{truth: formula}, amount{truth: held})
	}
	return held, nil
}
