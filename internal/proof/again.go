package proof

import (
	"context"
	"errors"
	"maps"
	"slices"
)

type sample struct {
	input        Case
	outcome      Outcome
	given, after map[string]amount
}

func (q *inquiry) sample() error {
	if q.samples != nil {
		return nil
	}
	var out []sample
	for i, c := range q.cases {
		s := sample{input: c, outcome: q.outcomes[i]}
		var err error
		if s.given, err = q.function.givenAmounts(c); err != nil {
			return err
		}
		if s.outcome.Panic == "" {
			if s.after, err = q.function.allAmounts(c, q.outcomes[i].Seen); err != nil {
				return err
			}
		}
		out = append(out, s)
	}
	for _, x := range q.studies {
		if !x.ran {
			continue
		}
		for _, s := range x.all() {
			out = append(out, sample{s.input, s.run.Outcome, s.names, s.after})
		}
	}
	q.samples = out
	return nil
}

func (q *inquiry) spares(ctx context.Context, r rule) (bool, error) {
	if held, err := q.stillHolds(ctx, true); err != nil || !held {
		return false, err
	}
	free, err := q.freely()
	if err != nil {
		return false, err
	}
	kept, err := free.expr(r.expr, free.how.given(q.function))
	if err != nil {
		return false, err
	}
	return free.find(ctx, free.allowed(goal{conditions: []Expr{simplify(Not(kept), free.stores)}}), true).Found, nil
}

func (q *inquiry) freely() (*view, error) {
	return q.view(nil, following{each: -1, fixed: q.lengths(nil)}, 0)
}

func (q *inquiry) seenToFail() bool {
	for _, s := range q.samples {
		if allowed, err := allHold(q.requires, s.given); err != nil || !allowed {
			if _, outside := errors.AsType[*outsideError](err); outside {
				return true
			}
			continue
		}
		if s.outcome.Panic != "" {
			return true
		}
		held, err := allHold(q.ensures, s.after)
		if _, outside := errors.AsType[*outsideError](err); outside || err == nil && !held {
			return true
		}
	}
	return false
}

func (q *inquiry) with(requires, ensures []rule) *inquiry {
	out := *q
	out.requires, out.ensures, out.doubts, out.free = requires, ensures, nil, nil
	out.plans = maps.Clone(q.plans)
	for n, p := range out.plans {
		own := *p
		out.plans[n] = &own
	}
	return &out
}

func (q *inquiry) stillHolds(ctx context.Context, wider bool) (bool, error) {
	if q.seenToFail() {
		return false, nil
	}
	switch {
	case q.function.plain():
		return q.plainHolds(ctx, wider)
	case q.ruled:
		return q.ruledHolds(ctx, wider)
	}
	held, err := q.followedHolds(ctx, wider)
	if err != nil || held || !wider || !q.function.loops() {
		return held, err
	}
	return q.ruledHolds(ctx, wider)
}

func (q *inquiry) plainHolds(ctx context.Context, wider bool) (bool, error) {
	if err := q.raiseDoubts(); err != nil {
		return false, err
	}
	doubts := q.doubts
	for _, x := range q.paths.gaps {
		doubts = append(doubts, x.gapDoubt())
	}
	for _, d := range doubts {
		if d.rule == nil && !wider {
			continue
		}
		question := q.question(d)
		question.Quick = true
		if !q.meter.Find(ctx, question).none() {
			return false, nil
		}
	}
	return true, nil
}

func (q *inquiry) followedHolds(ctx context.Context, wider bool) (bool, error) {
	if wider {
		if held, err := q.coversWider(ctx); err != nil || !held {
			return false, err
		}
	}
	for _, shown := range q.views {
		v, err := q.view(shown.shape, shown.how, shown.cells)
		if err != nil {
			return false, err
		}
		v.complete = true
		doubts := v.doubts
		if wider {
			if !v.find(ctx, v.allowed(goal{conditions: []Expr{v.opened()}}), true).none() {
				return false, nil
			}
			doubts = append(v.gapDoubts(), doubts...)
		}
		for _, d := range doubts {
			if (wider || d.rule != nil) && !v.settle(ctx, d).none() {
				return false, nil
			}
		}
		if wider {
			if kept, err := v.keepsEachTurn(ctx); err != nil || !kept {
				return false, err
			}
		}
	}
	return true, nil
}

func (q *inquiry) coversWider(ctx context.Context) (bool, error) {
	free, err := q.freely()
	if err != nil {
		return false, err
	}
	if held, err := q.readsInside(ctx, free); err != nil || !held || q.views[0].shape == nil {
		return held, err
	}
	for i, l := range q.function.slots() {
		most := int64(0)
		for _, v := range q.views {
			most = max(most, v.shape[i])
		}
		longer := Apply(OpLt, Bool, numberOf(most), number64(l.Length))
		if !free.find(ctx, free.allowed(goal{conditions: []Expr{longer}}), true).none() {
			return false, nil
		}
	}
	return true, nil
}

func (q *inquiry) readsInside(ctx context.Context, free *view) (bool, error) {
	for i, r := range q.requires {
		for k := range r.accesses {
			g, err := free.outside(&r.accesses[k], free.how.given(q.function))
			if err != nil {
				return false, err
			}
			g.conditions = slices.Concat(free.requires[:i], g.conditions)
			if !free.find(ctx, g, true).none() {
				return false, nil
			}
		}
	}
	return true, nil
}

func (q *inquiry) ruledHolds(ctx context.Context, wider bool) (bool, error) {
	find, tasks := q.byPlans, (*view).enoughFor
	if wider {
		free, err := q.freely()
		if err != nil {
			return false, err
		}
		if held, err := q.readsInside(ctx, free); err != nil || !held {
			return false, err
		}
		find, tasks = func() (*view, error) { return q.ownRules(ctx) }, (*view).tasks
	}
	v, err := find()
	if err != nil {
		return false, err
	}
	all, err := tasks(v)
	if err != nil {
		return false, err
	}
	for _, t := range all {
		if !wider && t.real.rule == nil {
			continue
		}
		a, err := v.decide(ctx, v.assuming(t.goal, t.facts), t.splits, 0)
		if err != nil || !a.none() {
			return false, err
		}
	}
	return true, nil
}
