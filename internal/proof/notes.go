package proof

import (
	"context"
	"fmt"
	"slices"
)

type anyResult struct {
	*view
	names []map[string]amount
}

func (q *inquiry) notes(ctx context.Context) []string {
	q.doing = "looking for rules that check nothing"
	if q.sample() != nil {
		return nil
	}
	var out []string
	for _, r := range q.ensures {
		note, err := q.ruleNote(ctx, r)
		if err != nil {
			return out
		}
		if note != "" {
			out = append(out, note)
		}
	}
	return out
}

func (q *inquiry) ruleNote(ctx context.Context, r rule) (string, error) {
	free, err := q.withAnyResult()
	if err != nil {
		return "", err
	}
	met, err := free.breaks(ctx, r, nil)
	if err != nil {
		return "", err
	}
	if met.none() {
		return fmt.Sprintf("%q holds for any result, so it shows only that the function doesn't panic; to show more, say what the result must be", r.text), nil
	}
	needless, err := q.needlessPart(ctx, free, r)
	if err != nil || needless == "" {
		return "", err
	}
	return fmt.Sprintf("%q holds without %q; leave that part out, since it only lets wrong results pass", r.text, needless), nil
}

func (q *inquiry) withAnyResult() (*anyResult, error) {
	if q.free != nil {
		return q.free, nil
	}
	f := q.function.free()
	of := &inquiry{Engine: q.Engine, name: q.name, function: f, requires: q.requires, stopped: q.stopped}
	v, err := of.view(nil, following{each: -1, fixed: of.lengths(nil)}, 0)
	if err != nil {
		return nil, err
	}
	free := &anyResult{view: v}
	for _, c := range chooseLists(f, slices.Concat(q.requires, q.ensures)) {
		if c.cells() > fewCells {
			continue
		}
		names, err := f.givenAmounts(c)
		if err != nil {
			return nil, err
		}
		if held, err := allHold(q.requires, names); err == nil && held {
			free.names = append(free.names, names)
		}
	}
	q.free = free
	return free, nil
}

func (a *anyResult) breaks(ctx context.Context, r rule, though *rule) (Answer, error) {
	for _, names := range a.names {
		if held, err := holds(r, names); err != nil || held {
			continue
		}
		if though == nil {
			return Answer{Found: true}, nil
		}
		if held, err := holds(*though, names); err == nil && held {
			return Answer{Found: true}, nil
		}
	}
	given := a.how.given(a.q.function)
	held, err := a.expr(r.expr, given)
	if err != nil {
		return Answer{}, err
	}
	wanted := []Expr{simplify(Not(held), a.stores)}
	if though != nil {
		held, err := a.expr(though.expr, given)
		if err != nil {
			return Answer{}, err
		}
		wanted = append(wanted, held)
	}
	return a.find(ctx, a.allowed(goal{conditions: wanted}), true), nil
}

type trimmed struct {
	term, beside, part Term
}

func (t Term) with(i int, arg Term) Term {
	t.Args = slices.Clone(t.Args)
	t.Args[i] = arg
	return t
}

func withoutPart(t Term) []trimmed {
	if t.Op != "&&" && t.Op != "||" {
		return nil
	}
	var out []trimmed
	for i, a := range slices.Backward(t.Args) {
		for _, s := range withoutPart(a) {
			s.term = t.with(i, s.term)
			if t.Op == "||" {
				s.beside = s.term
			}
			out = append(out, s)
		}
		if rest := t.Args[1-i]; t.Op == "||" && a.Op != "||" {
			out = append(out, trimmed{term: rest, beside: rest, part: a})
		}
	}
	return out
}

func (f Function) resultsIn(t Term) []string {
	lists := scope{lists: f.Returned}
	var out []string
	anyTerm(t, func(t Term) bool {
		if t.Name != "" && slices.ContainsFunc(f.Results, func(v Variable) bool { return v.answersTo(t.Name) }) {
			out = append(out, t.Name)
		}
		if l, ok := lists.list(t.Name); ok {
			out = append(out, l.Name)
		}
		return false
	})
	return out
}

func (q *inquiry) needlessPart(ctx context.Context, free *anyResult, r rule) (string, error) {
	for _, s := range withoutPart(r.term) {
		results := q.function.resultsIn(s.beside)
		if !slices.ContainsFunc(q.function.resultsIn(s.part), func(name string) bool { return slices.Contains(results, name) }) {
			continue
		}
		less := rule{where: r.where, text: r.text, term: s.term}
		var err error
		if less.expr, less.accesses, err = bindRule(less.term, q.function.afterwards()); err != nil {
			return "", err
		}
		lets, err := free.breaks(ctx, less, &r)
		if err != nil {
			return "", err
		}
		if !lets.Found {
			continue
		}
		if holds, err := q.with(q.requires, []rule{less}).stillHolds(ctx); err != nil || holds {
			return s.part.Text, err
		}
	}
	return "", nil
}
