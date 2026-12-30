package proof

import (
	"context"
	"fmt"
	"slices"
)

type calledAt struct {
	place    Place
	function string
}

func (e *Engine) withCalls(ctx context.Context, f Function, proven map[string][][]string) (Function, error) {
	known := map[string]Function{}
	var err error
	f.Steps, err = rewritten(f.Steps, func(s Step) ([]Step, error) {
		if s.Kind != StepCalled {
			return []Step{s}, nil
		}
		outside, asked, err := e.outsideOf(ctx, s, proven[s.What], known)
		if err != nil || !asked {
			return nil, err
		}
		s.Condition = outside
		return []Step{s}, nil
	})
	return f, err
}

func rewritten(steps []Step, each func(Step) ([]Step, error)) ([]Step, error) {
	var out []Step
	for _, s := range steps {
		parts := []*[]Step{&s.Then, &s.Else, &s.Body}
		if s.Loop != nil {
			l := *s.Loop
			s.Loop = &l
			parts = append(parts, &l.Test, &l.After)
		}
		for _, part := range parts {
			var err error
			if *part, err = rewritten(*part, each); err != nil {
				return nil, err
			}
		}
		by, err := each(s)
		if err != nil {
			return nil, err
		}
		out = append(out, by...)
	}
	return out, nil
}

func (e *Engine) outsideOf(ctx context.Context, s Step, proofs [][]string, known map[string]Function) (outside Expr, asked bool, err error) {
	if len(proofs) == 0 {
		return Expr{}, false, nil
	}
	f, read := known[s.What]
	if !read {
		if f, err = e.meter.read(ctx, e.reader, s.What); err != nil {
			return Expr{}, false, unlessItsOwn(ctx, err)
		}
		known[s.What] = f
	}
	if len(f.Params) != len(s.Values) {
		return Expr{}, false, flawed("the translated function gives %d values to the %d parameters of %s", len(s.Values), len(f.Params), s.What)
	}
	given := map[string]Expr{}
	for i, p := range f.Params {
		given[p.Name] = s.Values[i]
	}
	for _, m := range f.Memories {
		given[m.Name] = Read(m)
	}
	outside = Truth(true)
	for i, texts := range proofs {
		requires, err := parseRules(fmt.Sprintf("requires of proof %d of %s", i+1, s.What), texts, e.reader)
		if err == nil {
			err = bindRules(requires, f.before())
		}
		if err != nil {
			return Expr{}, false, nil
		}
		met := Truth(true)
		for _, r := range conditions(requires) {
			if r, err = resolve(r, given); err != nil {
				return Expr{}, false, err
			}
			met = Both(met, r)
		}
		outside = Both(outside, Not(met))
	}
	return outside, true, nil
}

func unlessItsOwn(ctx context.Context, err error) error {
	if ctx.Err() != nil || IsScarcity(err) {
		return err
	}
	return nil
}

func (w *walker) callsOutside(s Step, st state) error {
	outside, err := typed(s.Condition, Bool, st.vars)
	if err != nil {
		return err
	}
	if reached := simplify(Both(*st.live, outside), w.stores); !isZero(reached) {
		w.called = append(w.called, panicPoint{reached: reached, what: s.What, place: s.Place, facts: len(w.assumed)})
	}
	return nil
}

func (r *exactRun) callsOutside(s Step, env environment) {
	left := r.left
	outside, err := r.value(s.Condition, env)
	r.left = left
	if err == nil && outside.number.Sign() != 0 {
		r.outside = append(r.outside, calledAt{s.Place, s.What})
	}
}

func (q *inquiry) callsOutside(ctx context.Context) []string {
	q.doing = "looking for calls outside the requires of a proven function"
	var out []string
	var noted []calledAt
	q.reached(ctx, func(p paths) []panicPoint { return p.called }, Truth(true), func(x panicPoint) bool {
		return slices.Contains(noted, calledAt{x.place, x.what})
	}, func(x panicPoint, a Answer) {
		at := calledAt{x.place, x.what}
		if input, found := q.callingOutside(at, a); found {
			noted = append(noted, at)
			out = append(out, fmt.Sprintf("for %s, the call of %s at %s:%d breaks the requires of every proof of %s; correct the call, or let a proof of %s allow it", q.function.shown(input), x.what, x.place, x.place.Spot, x.what, x.what))
		}
	})
	return out
}

func (q *inquiry) callingOutside(at calledAt, a Answer) (Case, bool) {
	var inputs []Case
	if a.Found {
		inputs = append(inputs, a.Case)
	}
	for _, s := range q.samples {
		inputs = append(inputs, s.input)
	}
	for _, c := range inputs {
		if allowed, err := q.function.meets(q.requires, c); err != nil || !allowed {
			continue
		}
		if run, err := q.function.follow(q.stopped, c, mostRun, leastPick); err == nil && slices.Contains(run.outside, at) {
			return c, true
		}
	}
	return Case{}, false
}
