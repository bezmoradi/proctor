package proof

import (
	"context"
	"errors"
	"maps"
)

type sample struct {
	given, after map[string]amount
	panics       bool
}

func (q *inquiry) sample() error {
	for i, c := range q.cases {
		s := sample{panics: q.outcomes[i].Panic != ""}
		var err error
		if s.given, err = q.function.givenAmounts(c); err != nil {
			return err
		}
		if !s.panics {
			if s.after, err = q.function.allAmounts(c, q.outcomes[i].Seen); err != nil {
				return err
			}
		}
		q.samples = append(q.samples, s)
	}
	for _, x := range q.studies {
		if !x.ran {
			continue
		}
		for _, s := range x.all() {
			q.samples = append(q.samples, sample{s.names, s.after, s.run.Panic != ""})
		}
	}
	return nil
}

func (q *inquiry) seenToFail() bool {
	for _, s := range q.samples {
		if allowed, err := allHold(q.requires, s.given); err != nil || !allowed {
			if _, outside := errors.AsType[*outsideError](err); outside {
				return true
			}
			continue
		}
		if s.panics {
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

func (q *inquiry) stillHolds(ctx context.Context) (bool, error) {
	if q.seenToFail() {
		return false, nil
	}
	switch {
	case q.function.plain():
		return q.plainHolds(ctx)
	case q.ruled:
		return q.ruledHolds(ctx)
	}
	return q.followedHolds(ctx)
}

func (q *inquiry) plainHolds(ctx context.Context) (bool, error) {
	if err := q.raiseDoubts(); err != nil {
		return false, err
	}
	for _, d := range q.doubts {
		if d.rule == nil {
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

func (q *inquiry) followedHolds(ctx context.Context) (bool, error) {
	for _, shown := range q.views {
		v, err := q.view(shown.shape, shown.how, shown.cells)
		if err != nil {
			return false, err
		}
		v.complete = true
		for _, d := range v.doubts {
			if d.rule != nil && !v.settle(ctx, d).none() {
				return false, nil
			}
		}
	}
	return true, nil
}

func (q *inquiry) ruledHolds(ctx context.Context) (bool, error) {
	v, err := q.byPlans()
	if err != nil {
		return false, err
	}
	tasks, err := v.enoughFor()
	if err != nil {
		return false, err
	}
	for _, t := range tasks {
		if t.real.rule == nil {
			continue
		}
		a, err := v.decide(ctx, v.assuming(t.goal, t.facts), t.splits, 0)
		if err != nil || !a.none() {
			return false, err
		}
	}
	return true, nil
}
