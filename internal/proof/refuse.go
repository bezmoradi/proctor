package proof

import (
	"context"
	"errors"
	"fmt"
	"slices"
)

func (q *inquiry) refuseAll(ctx context.Context, entries []rule, proven Verdict) (Verdict, error) {
	if err := q.sample(); err != nil {
		return Verdict{}, err
	}
	for _, entry := range entries {
		broken, err := q.refuse(ctx, entry)
		if err != nil {
			return Verdict{}, err
		}
		if broken != nil {
			return *broken, nil
		}
	}
	return proven, nil
}

func (q *inquiry) refuse(ctx context.Context, entry rule) (*Verdict, error) {
	q.doing = fmt.Sprintf("finding out whether ensures refuses %q", entry.text)
	for _, s := range q.samples {
		if err := q.notReal(entry, s); err != nil {
			return nil, err
		}
	}
	of := &inquiry{Engine: q.Engine, name: q.name, function: q.function.free(), requires: append(slices.Clip(q.requires), entry), stopped: q.stopped}
	err := of.checkRequires(ctx)
	if refused, ok := errors.AsType[*Refusal](err); ok && refused.Rule == RuleNoInput {
		return nil, entry.refusal(errors.New("no result of an input that requires allows is like this; correct the entry"))
	} else if ok {
		return nil, err
	}
	if err != nil {
		return nil, fmt.Errorf("whether a result can be as refuses says, %q: %w", entry.text, err)
	}
	c, found, err := of.accepted(ctx, q.ensures)
	if err != nil {
		return nil, fmt.Errorf("whether ensures refuses %q: %w", entry.text, err)
	}
	if !found {
		return nil, nil
	}
	input := Case{Values: c.Values[:len(q.function.Params)], Memories: c.Memories[:len(q.function.Memories)]}
	outcomes, err := q.run(ctx, []Case{input})
	if err != nil {
		return nil, err
	}
	s := sample{input: input, outcome: outcomes[0]}
	if s.given, err = q.function.givenAmounts(input); err != nil {
		return nil, err
	}
	if s.outcome.Panic != "" {
		return nil, fmt.Errorf("Z3 found no input that makes the function panic, but %s does; %s", q.function.shown(input), ourMistake)
	}
	if s.after, err = q.function.allAmounts(input, s.outcome.Seen); err != nil {
		return nil, err
	}
	if err := q.notReal(entry, s); err != nil {
		return nil, err
	}
	given := q.function.shownGiven(input)
	wrong, err := q.function.shownWrong(of.function, c)
	if err != nil {
		return nil, err
	}
	return &Verdict{
		Result: Broken, Input: given, Gives: q.function.toldResults(input, s.outcome),
		Breaks: fmt.Sprintf("refuses %q: the rules of ensures accept %s; make them ask for more", entry.text, toldInputs(wrong)),
	}, nil
}

func (f Function) shownWrong(free Function, c Case) ([]Input, error) {
	out := slices.DeleteFunc(free.shownGiven(c), func(in Input) bool {
		return !slices.ContainsFunc(f.Results, func(r Variable) bool { return r.Name == in.Name }) && !slices.ContainsFunc(f.Returned, func(l List) bool { return l.Name == in.Name })
	})
	for _, l := range free.Given[len(f.Given):] {
		if slices.ContainsFunc(out, func(in Input) bool { return in.Name == l.Name }) {
			continue
		}
		v, err := l.amount(free.numbers(c), free.reads(c), free.Memories)
		if err != nil {
			return nil, err
		}
		out = append(out, Input{l.Name, v.String()})
	}
	return out, nil
}

func (q *inquiry) notReal(entry rule, s sample) error {
	if s.outcome.Panic != "" {
		return nil
	}
	if allowed, err := allHold(q.requires, s.given); err != nil || !allowed {
		return nil
	}
	if held, err := holds(entry, s.after); err != nil || !held {
		return nil
	}
	return entry.refusal(fmt.Errorf("this is what the function returns: for %s it gives %s; describe a wrong result", q.function.shown(s.input), q.function.toldResults(s.input, s.outcome)))
}

func (q *inquiry) accepted(ctx context.Context, ensures []rule) (Case, bool, error) {
	for _, s := range q.studies {
		if held, err := allHold(ensures, s.names); s.allowed && err == nil && held {
			return s.input, true, nil
		}
	}
	free, err := q.freely()
	if err != nil {
		return Case{}, false, err
	}
	g, err := free.meeting(ensures)
	if err != nil {
		return Case{}, false, err
	}
	a := free.find(ctx, g, false)
	if a.none() {
		return Case{}, false, nil
	}
	c, found, err := q.anywhere(ctx, -1, func(v *view) (goal, bool) {
		g, err := v.meeting(ensures)
		return g, err == nil
	})
	switch {
	case err != nil:
		return Case{}, false, err
	case !found && a.Undecided != "":
		return Case{}, false, errors.New(a.Undecided)
	case !found:
		return Case{}, false, errors.New("Z3 found a result they accept, but none that Proctor can show; let the entry describe one with shorter lists")
	}
	met, err := q.function.meets(slices.Concat(q.requires, ensures), c)
	if err == nil && !met {
		err = fmt.Errorf("Z3 found that they accept %s, but by exact arithmetic they don't; %s", q.function.shown(c), ourMistake)
	}
	return c, err == nil, err
}

func (v *view) meeting(rules []rule) (goal, error) {
	given := v.how.given(v.q.function)
	var g goal
	for _, r := range rules {
		for i := range r.accesses {
			out, err := v.outside(&r.accesses[i], given)
			if err != nil {
				return goal{}, err
			}
			inside := Not(out.conditions[0])
			for _, b := range slices.Backward(out.bound) {
				inside = Apply(OpEvery, Bool, Read(b), inside)
			}
			g.conditions = append(g.conditions, simplify(inside, v.stores))
		}
		held, err := v.expr(r.expr, given)
		if err != nil {
			return goal{}, err
		}
		g.conditions = append(g.conditions, held)
	}
	return v.allowed(g), nil
}
