package proof

import (
	"context"
	"errors"
	"fmt"
	"slices"
)

func (q *inquiry) seenFalse() error {
	seen := slices.Clone(q.studies)
	slices.SortStableFunc(seen, func(a, b *study) int { return int(q.shapeOf(a.input).total() - q.shapeOf(b.input).total()) })
	for _, s := range seen {
		if !s.allowed || !s.ran {
			continue
		}
		for _, h := range s.run.heads {
			if !h.ran {
				continue
			}
			if err := q.falseAt(s, h); err != nil {
				return err
			}
		}
	}
	return nil
}

func (q *inquiry) falseAt(s *study, h head) error {
	p := q.plans[h.loop]
	if len(p.keeps) == 0 {
		return nil
	}
	if err := q.stopped(); err != nil {
		return err
	}
	f := q.function.atLoop(p.loop, p.keeps)
	env := q.function.withGiven(h.env, s.input)
	names, err := f.amounts(env.numbers(), env.item)
	if err != nil {
		return err
	}
	for _, r := range p.keeps {
		held, err := holds(r, names)
		if errors.Is(err, errTooMuch) {
			return nil
		}
		what := fmt.Sprintf("is false before turn %d", h.turn)
		if outside, ok := errors.AsType[*outsideError](err); ok {
			what = fmt.Sprintf("reads %s outside %s before turn %d", outside.text, outside.list, h.turn)
		} else if err != nil {
			return err
		}
		if err == nil && held {
			continue
		}
		at := &point{plan: p, changed: p.assigned}
		there, err := at.shownHead(q.function, h.env, false)
		if err != nil {
			return err
		}
		told := toldInputs(there)
		if told != "" {
			told = "; there " + told
		}
		return errors.New(p.line("keeps %q %s for %s%s", r.text, what, q.function.shown(s.input), told))
	}
	return nil
}

func (q *inquiry) compareByRules(ctx context.Context, v *view) (Verdict, error) {
	if !slices.ContainsFunc(q.studies, func(s *study) bool { return s.allowed }) {
		return Verdict{}, errors.New(noInputSeen)
	}
	q.doing = comparing
	tasks, err := v.tasks()
	if err != nil {
		return Verdict{}, err
	}
	used := append(v.expressions(), v.assumed...)
	for _, t := range tasks {
		used = append(used, t.goal.conditions...)
	}
	if err := q.checkBoth(ctx, used); err != nil {
		return Verdict{}, err
	}
	if err := q.checkRules(ctx, chooseLists); err != nil {
		return Verdict{}, err
	}
	if err := q.checkLoopRules(ctx); err != nil {
		return Verdict{}, err
	}
	if err := q.coverLoops(ctx, v); err != nil {
		return Verdict{}, err
	}
	if err := q.addWrittenTurns(ctx); err != nil {
		return Verdict{}, err
	}
	if err := q.runAll(ctx); err != nil {
		return Verdict{}, err
	}
	q.doing = comparing
	if err := q.seenFalse(); err != nil {
		return Verdict{}, err
	}
	agreed, allowed := 0, false
	for _, s := range q.studies {
		if s.breaks != nil {
			return Verdict{}, fmt.Errorf("the rules at the loops were proven to rule out that %s breaks, but %s does it; %s", s.breaks.name(), q.function.shown(s.input), ourMistake)
		}
		if !s.ran {
			continue
		}
		for _, o := range s.all() {
			if err := v.retrace(o); err != nil {
				return Verdict{}, err
			}
		}
		agreed++
		allowed = allowed || s.allowed
	}
	if !allowed {
		return Verdict{}, q.function.uncompared()
	}
	return Verdict{Result: Proven, Cases: agreed}, nil
}

func (q *inquiry) checkLoopRules(ctx context.Context) error {
	for _, s := range q.function.allLoops() {
		p := q.plans[s.Loop.Number]
		rules := p.rules()
		if len(rules) == 0 {
			continue
		}
		f := q.function.atLoop(p.loop, rules)
		cases := slices.DeleteFunc(chooseLists(f, rules), func(c Case) bool { return c.cells() > fewCells })
		if err := q.compareParts(ctx, partsOf(rules), f, cases); err != nil {
			return err
		}
	}
	return nil
}

const farTurns = 100

type cover struct {
	visit
	turns int
	loop  *point
}

func (q *inquiry) covered(c cover) bool {
	return slices.ContainsFunc(q.studies, func(s *study) bool {
		if !s.allowed || !s.ran {
			return false
		}
		return slices.ContainsFunc(s.all(), func(o *study) bool { return o.run.covers(c) })
	})
}

func (f followed) covers(c cover) bool {
	if c.loop != nil {
		return f.turns[c.loop.loop.Number] >= c.turns
	}
	for v := range f.visits {
		if v.sameSide(c.visit) {
			return true
		}
	}
	return false
}

func (q *inquiry) coverLoops(ctx context.Context, v *view) error {
	for _, s := range v.sides {
		c := cover{place: s.place, yes: s.yes, of: s.of}
		if q.covered(c) {
			continue
		}
		q.doing = "looking for an input that takes " + s.what()
		a, err := v.decide(ctx, v.assuming(goal{conditions: []Expr{s.taken}}, len(v.assumed)), nil, 0)
		if err != nil {
			return err
		}
		if a.none() {
			continue
		}
		if err := q.cover(ctx, c); err != nil {
			return err
		}
		if !q.covered(c) {
			if err := q.coverFar(ctx, v, s); err != nil {
				return err
			}
		}
		if !q.covered(c) {
			advice := ""
			if s.grows {
				advice = "; if the list always has room, show it with a rule at the loop about its length, such as len(out) == 2 * turns"
			}
			return fmt.Errorf("no input was found that takes %s, to compare it with the %s%s", s.what(), q.function.real(), advice)
		}
	}
	if err := q.varySides(v.sides); err != nil {
		return err
	}
	for _, p := range v.points {
		c := cover{place: p.place, yes: true, turns: 2, loop: p}
		if q.covered(c) || isZero(p.inside) {
			continue
		}
		if err := q.cover(ctx, c); err != nil {
			return err
		}
		if q.covered(c) {
			continue
		}
		impossible, err := q.neverTwice(ctx, c)
		if err != nil {
			return err
		}
		if !impossible {
			return errors.New(p.line("no input was found that takes two turns, to compare them with the %s", q.function.real()))
		}
	}
	return q.addMistakenTurns(ctx)
}

func (q *inquiry) learnShort(c Case) error {
	if err := q.learn(c); !errors.Is(err, errTooLong) {
		return err
	}
	return nil
}

func (q *inquiry) coverFar(ctx context.Context, v *view, s side) error {
	if len(q.function.slots()) > 0 {
		return nil
	}
	for _, most := range []int64{farTurns, farTurns * farTurns} {
		near := q.within(0, -most, most)
		a, err := v.ask(ctx, v.assuming(goal{conditions: append(near, s.taken)}, len(v.assumed)), q.function.Params, false, true)
		if err != nil {
			return err
		}
		if a.metValues() {
			if err := q.learnShort(v.whole(Case{Values: a.Values})); err != nil {
				return err
			}
		}
	}
	return nil
}

func (c cover) taken(v *view) Expr {
	out := Truth(false)
	for _, s := range slices.Concat(v.sides, v.settled) {
		if s.sameSide(c.visit) && s.turn >= c.turns {
			out = shorterTruth(Either(out, s.taken), out, s.taken)
		}
	}
	return out
}

func (q *inquiry) cover(ctx context.Context, c cover) error {
	for _, each := range []int{2, 4, searchTurns} {
		found, ok, err := q.anywhere(ctx, each, func(v *view) (goal, bool) {
			return v.allowed(goal{conditions: []Expr{c.taken(v), Not(v.opened())}}), true
		})
		if err != nil {
			return err
		}
		if ok {
			return q.learn(found)
		}
	}
	return nil
}

func (q *inquiry) neverTwice(ctx context.Context, c cover) (bool, error) {
	v, err := q.view(nil, following{each: 2, fixed: q.lengths(nil)}, 0)
	if err != nil {
		return false, err
	}
	return v.find(ctx, v.allowed(goal{conditions: []Expr{Either(c.taken(v), v.opened())}}), false).none(), nil
}

func (q *inquiry) addMistakenTurns(ctx context.Context) error {
	most := make(shape, len(q.function.slots()))
	for i := range most {
		most[i] = searchLength
	}
	v, err := q.view(most, following{each: searchLength, fixed: q.lengths(most)}, 0)
	if err != nil {
		return err
	}
	return q.addMistaken(ctx, v, q.learnShort)
}

func (v *view) keepsEachTurn(ctx context.Context) (bool, error) {
	for _, h := range v.heads {
		broken, err := v.brokenAt(h)
		if err != nil {
			return false, err
		}
		for _, g := range broken {
			if !v.find(ctx, v.allowed(g), true).none() {
				return false, nil
			}
		}
	}
	return true, nil
}

func (v *view) brokenAt(h *turnHead) ([]goal, error) {
	var out []goal
	values := v.atLoop(h.vars)
	earlier := []Expr{h.live}
	add := func(r *rule) (Expr, error) {
		for i := range r.accesses {
			g, err := v.outside(&r.accesses[i], values)
			if err != nil {
				return Expr{}, err
			}
			out = append(out, goal{slices.Concat(earlier, g.conditions), g.bound})
		}
		return v.expr(r.expr, values)
	}
	for i := range h.keeps {
		held, err := add(&h.keeps[i])
		if err != nil {
			return nil, err
		}
		out = append(out, goal{conditions: []Expr{h.live, simplify(Not(held), v.stores)}})
		earlier = append(earlier, held)
	}
	if h.decreases == nil {
		return out, nil
	}
	now, err := add(h.decreases)
	if err != nil {
		return nil, err
	}
	if h.inside.Op != "" {
		out = append(out, goal{conditions: []Expr{h.inside, Apply(OpLt, Bool, now, zeroOf(now.Type))}})
	}
	if h.last != nil {
		before, err := v.expr(h.decreases.expr, v.atLoop(h.last.vars))
		if err != nil {
			return nil, err
		}
		out = append(out, goal{conditions: []Expr{h.live, Apply(OpLe, Bool, before, now)}})
	}
	return out, nil
}
