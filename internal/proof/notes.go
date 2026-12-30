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
	q.doing = "looking for rules of ensures that check nothing"
	if q.sample() != nil {
		return nil
	}
	out := q.callsOutside(ctx)
	q.doing = "looking for rules of ensures that check nothing"
	empty := 0
	for _, r := range q.ensures {
		anything, needless, err := q.checksLittle(ctx, r)
		switch {
		case err != nil:
			return out
		case anything && r.overflow:
			empty++
		case anything:
			empty++
			out = append(out, fmt.Sprintf("%q holds for any result, so it shows only that the function doesn't panic; to show more, say what the result must be", r.text))
		case needless != "":
			out = append(out, fmt.Sprintf("%q holds without %q; leave that part out, since it only lets wrong results pass", r.text, needless))
		}
		if anything {
			continue
		}
		unasked, err := q.unasked(ctx, r)
		out = append(out, unasked...)
		if err != nil {
			return out
		}
	}
	if empty == len(q.ensures) {
		return out
	}
	out = append(out, q.unruledChanges()...)
	q.doing = "looking for rules of requires that the proof doesn't need"
	kept := q.requires
	for _, r := range q.requires {
		fewer := slices.DeleteFunc(slices.Clone(kept), func(k rule) bool { return k.where == r.where })
		spare, err := q.with(fewer, q.ensures).spares(ctx, r)
		if err != nil {
			return out
		}
		if spare {
			kept = fewer
			out = append(out, fmt.Sprintf("the proof holds without requires %q; leave it out, so callers needn't keep to it", r.text))
		}
	}
	return out
}

func (q *inquiry) checksLittle(ctx context.Context, r rule) (anything bool, needless string, err error) {
	free, err := q.withAnyResult()
	if err != nil {
		return false, "", err
	}
	broken, err := free.breaks(ctx, r, nil)
	if err != nil || broken.none() {
		return err == nil, "", err
	}
	needless, err = q.needlessPart(ctx, free, r)
	return false, needless, err
}

func (q *inquiry) withAnyResult() (*anyResult, error) {
	if q.free != nil {
		return q.free, nil
	}
	f := q.function.free()
	of := &inquiry{Engine: q.Engine, name: q.name, function: f, requires: q.requires, stopped: q.stopped}
	v, err := of.freely()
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
		less, err := q.instead(r, s.term)
		if err != nil {
			return "", err
		}
		lets, err := free.breaks(ctx, less, &r)
		if err != nil {
			return "", err
		}
		if !lets.Found {
			continue
		}
		if holds, err := q.with(q.requires, []rule{less}).stillHolds(ctx, false); err != nil || holds {
			return s.part.Text, err
		}
	}
	return "", nil
}

func (q *inquiry) instead(r rule, t Term) (rule, error) {
	out := rule{where: r.where, text: r.text, term: t}
	var err error
	out.expr, out.accesses, err = bindRule(t, q.function.afterwards())
	return out, err
}

func (q *inquiry) alwaysHolds(ctx context.Context, r rule, t Term) (bool, error) {
	asked, err := q.instead(r, t)
	if err != nil {
		return false, err
	}
	return q.with(q.requires, []rule{asked}).stillHolds(ctx, false)
}

func (q *inquiry) unasked(ctx context.Context, r rule) (out []string, err error) {
	for _, s := range withoutPart(r.term) {
		if len(q.function.resultsIn(s.beside)) == 0 || !q.function.isCondition(s.beside) || len(q.function.resultsIn(s.part)) == 0 {
			continue
		}
		holds, err := q.alwaysHolds(ctx, r, s.term)
		if err != nil {
			return out, err
		}
		if holds {
			out = append(out, fmt.Sprintf("%q never asks for %q, since the rest of it holds for every input that requires allows; add a rule for what the function does give", r.text, s.part.Text))
		}
	}
	for _, t := range q.function.ranges(r.term) {
		start, end := t.Args[1], t.Args[2]
		holds, err := q.alwaysHolds(ctx, r, Term{Op: "<=", Args: []Term{end, start}, Text: end.Text + " <= " + start.Text})
		if err != nil {
			return out, err
		}
		if holds {
			out = append(out, fmt.Sprintf("%q never looks at an item, since %s is never more than %s; add a rule for what the function does give", t.Text, end.Text, start.Text))
		}
	}
	return out, nil
}

func (f Function) isCondition(t Term) bool {
	if len(f.resultsIn(t)) == 0 {
		return true
	}
	switch t.Op {
	case "&&", "||":
		return f.isCondition(t.Args[0]) && f.isCondition(t.Args[1])
	case "!":
		return f.isCondition(t.Args[0])
	case "==", "!=":
		return t.Args[0].Name == nilKind || t.Args[1].Name == nilKind
	case "":
		return slices.ContainsFunc(f.Results, func(v Variable) bool { return v.Type.IsBool() && v.answersTo(t.Name) })
	}
	return false
}

func (f Function) ranges(t Term) []Term {
	if t.Op == "every" {
		if len(f.resultsIn(t.Args[2])) > 0 {
			return []Term{t}
		}
		return nil
	}
	var out []Term
	for _, a := range t.Args {
		out = append(out, f.ranges(a)...)
	}
	return out
}
