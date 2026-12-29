package proof

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
)

const mostSplits = 3

type task struct {
	at     *point
	state  map[string]Expr
	goal   goal
	facts  int
	splits []side
	told   func(state string) string
	real   *doubt
}

type failure struct {
	why      error
	input    *Case
	ruleless bool
}

type moment struct {
	at      *point
	vars    map[string]Expr
	reached Expr
	facts   int
	state   map[string]Expr
	first   bool
	splits  []side
}

func (p *plan) line(format string, args ...any) string {
	return fmt.Sprintf("%s: the loop %q: %s", p.place, p.loop.Line, fmt.Sprintf(format, args...))
}

func (p *plan) named() string { return fmt.Sprintf("the loop %q, at %s", p.loop.Line, p.place) }

func from(state string) string {
	if state == "" {
		return ""
	}
	return ": from " + state + ", which the loop may never reach"
}

func (m moment) told(state string) string {
	switch {
	case !m.first:
		return from(state)
	case state == "":
		return ""
	}
	return ": with " + state
}

func (m moment) task(broken goal, told func(state string) string) task {
	broken.conditions = append([]Expr{m.reached}, broken.conditions...)
	return task{at: m.at, state: m.state, goal: broken, facts: m.facts, splits: m.splits, told: told}
}

func (v *view) moments(p *point) []moment {
	out := []moment{{at: p, vars: p.start, reached: p.live, facts: p.facts, state: p.start, first: true}}
	if p.again.live != nil {
		out = append(out, moment{at: p, vars: p.again.vars, reached: *p.again.live, facts: p.through, state: p.head, splits: ofBranches(v.sides[p.sides[0]:p.sides[1]])})
	}
	return out
}

func (v *view) keeps(m moment) ([]task, error) {
	p, values := m.at, m.at.withEntry(v.atLoop(m.vars))
	earlier, err := v.all(p.own, values)
	if err != nil {
		return nil, err
	}
	var out []task
	for i := range p.keeps {
		r := &p.keeps[i]
		reads, err := v.outsideOf(m, "keeps", r, values, earlier)
		if err != nil {
			return nil, err
		}
		held, err := v.expr(r.expr, values)
		if err != nil {
			return nil, err
		}
		earlier = append(earlier, held)
		out = append(append(out, reads...), m.task(goal{conditions: []Expr{simplify(Not(held), v.stores)}}, func(state string) string {
			if m.first {
				return p.line("keeps %q may be false before the first turn%s", r.text, m.told(state))
			}
			return p.line("a turn may not keep %q%s", r.text, m.told(state))
		}))
	}
	return out, nil
}

func (v *view) outsideOf(m moment, key string, r *rule, values map[string]Expr, earlier []Expr) ([]task, error) {
	var out []task
	for i := range r.accesses {
		a := &r.accesses[i]
		g, err := v.outside(a, values)
		if err != nil {
			return nil, err
		}
		g.conditions = slices.Concat(earlier, g.conditions)
		out = append(out, m.task(g, func(state string) string {
			return m.at.line("%s %q may read %s outside %s%s", key, r.text, a.text, a.list, m.told(state))
		}))
	}
	return out, nil
}

func (v *view) falls(p *point) ([]task, error) {
	if isZero(p.inside) {
		return nil, nil
	}
	now := moment{at: p, vars: p.head, reached: p.inside, facts: p.facts + len(p.own) + len(p.keeps), state: p.head}
	measure, text := p.loop.Left, ""
	if p.decreases != nil {
		measure, text = p.decreases.expr, p.decreases.text
	}
	if measure.Op == "" {
		return []task{now.task(goal{}, func(string) string { return p.unended() })}, nil
	}
	told := func(what string) func(string) string {
		return func(state string) string {
			switch {
			case p.decreases == nil && p.by != "":
				return p.wrongLeft(what + from(state))
			case p.decreases == nil:
				return p.unended()
			}
			return p.line("decreases %q %s%s", text, what, from(state))
		}
	}
	var out []task
	left, err := v.expr(measure, v.atLoop(p.head))
	if err != nil {
		return nil, err
	}
	if p.decreases != nil {
		if out, err = v.outsideOf(now, "decreases", p.decreases, v.atLoop(p.head), nil); err != nil {
			return nil, err
		}
	}
	out = append(out, now.task(goal{conditions: []Expr{Apply(OpLt, Bool, left, zeroOf(left.Type))}}, told("may be negative at the start of a turn")))
	if p.again.live == nil {
		return out, nil
	}
	later := v.moments(p)[1]
	if p.decreases != nil {
		all, err := v.all(append(slices.Clone(p.own), conditions(p.keeps)...), p.withEntry(v.atLoop(later.vars)))
		if err != nil {
			return nil, err
		}
		reads, err := v.outsideOf(later, "decreases", p.decreases, v.atLoop(later.vars), all)
		if err != nil {
			return nil, err
		}
		out = append(out, reads...)
	}
	next, err := v.expr(measure, v.atLoop(later.vars))
	if err != nil {
		return nil, err
	}
	return append(out, later.task(goal{conditions: []Expr{Apply(OpLe, Bool, left, next)}}, told("may not fall in a turn"))), nil
}

func (p *plan) unended() string {
	if p.loop.Called != "" {
		return p.line("it isn't shown that it ends, and a loop in a called function takes no rules; let requires limit its turns")
	}
	return p.line("it isn't shown that it ends; give decreases, a whole number that is never negative at the start of a turn and smaller after it")
}

func (v *view) enough(shown, end string, p *point) func(string) string {
	return func(state string) string {
		told := "keeps isn't enough to show " + shown
		switch {
		case p.loop.Called != "":
			told = "it needs a rule to show " + shown + ", and a loop in a called function takes no rules"
		case !p.listed:
			told = "it needs a rule under loops to show " + shown
		}
		if state != "" {
			told += from(state) + ", " + end
		}
		return p.line("%s", told)
	}
}

func (v *view) enoughFor() ([]task, error) {
	var out []task
	add := func(p *point, d doubt, facts int, g goal, shown, end string) {
		t := task{at: p, goal: g, facts: facts, real: &d}
		if p != nil {
			t.state, t.told = p.head, v.enough(shown, end, p)
		}
		out = append(out, t)
	}
	for _, x := range v.panics {
		if v.q.pastPanics {
			break
		}
		add(x.loop, x.doubt(), x.facts, goal{conditions: []Expr{x.reached}}, fmt.Sprintf("that it doesn't panic (%s, at %s)", panicText(x.what, x.or), x.place), "it may panic")
	}
	for _, x := range v.gaps {
		add(x.loop, x.gapDoubt(), x.facts, goal{conditions: []Expr{x.reached}}, fmt.Sprintf("that it never %s at %s", x.what, x.place), "it may")
	}
	for _, o := range v.outs {
		values := maps.Clone(v.caller)
		for i, r := range v.q.function.Results {
			values[r.Name] = o.values[i]
		}
		for _, m := range v.q.function.Memories {
			values[atTheEnd+m.Name] = o.vars[m.Name]
		}
		for i := range v.q.ensures {
			r := &v.q.ensures[i]
			for k := range r.accesses {
				a := &r.accesses[k]
				g, err := v.outside(a, values)
				if err != nil {
					return nil, err
				}
				g.conditions = append([]Expr{o.reached}, g.conditions...)
				d := doubt{asks: "whether " + a.text + " in " + r.text + " reads outside " + a.list, rule: r, access: a}
				add(o.loop, d, len(v.assumed), g, fmt.Sprintf("that %s doesn't read outside %s in %s", a.text, a.list, r.text), "it may")
			}
			held, err := v.expr(r.expr, values)
			if err != nil {
				return nil, err
			}
			d := ruleDoubt(r, o.reached, held)
			add(o.loop, d, len(v.assumed), goal{conditions: []Expr{o.reached, d.broken}}, r.text, r.text+" may be false")
		}
	}
	return out, nil
}

func (v *view) tasks() ([]task, error) {
	var out []task
	for _, p := range v.points {
		for _, m := range v.moments(p) {
			more, err := v.keeps(m)
			if err != nil {
				return nil, err
			}
			out = append(out, more...)
		}
	}
	for _, p := range v.points {
		more, err := v.falls(p)
		if err != nil {
			return nil, err
		}
		out = append(out, more...)
	}
	more, err := v.enoughFor()
	return append(out, more...), err
}

func (v *view) assuming(g goal, facts int) goal {
	return goal{slices.Concat(v.requires, v.assumed[:facts], g.conditions), g.bound}
}

func (v *view) ask(ctx context.Context, g goal, wanted []Variable, whole, quick bool) (Answer, error) {
	question, possible, err := v.question(g)
	if err != nil || !possible {
		return Answer{}, err
	}
	question.Definitions = needed(v.definitions, slices.Concat(question.Conditions, reads(wanted)))
	question.Wanted, question.Whole, question.Quick = wanted, whole, quick
	return v.q.meter.Find(ctx, question), nil
}

func reads(list []Variable) []Expr {
	out := make([]Expr, len(list))
	for i, v := range list {
		out[i] = Read(v)
	}
	return out
}

func (a Answer) none() bool { return !a.Found && a.Undecided == "" }

func (a Answer) metValues() bool { return a.Found || len(a.Values) > 0 }

func (v *view) decide(ctx context.Context, g goal, splits []side, depth int) (Answer, error) {
	var a Answer
	for _, whole := range []bool{true, false} {
		var err error
		if a, err = v.ask(ctx, g, v.q.function.Params, whole, true); err != nil || a.none() || a.Found {
			return a, err
		}
	}
	if a.metValues() {
		return a, nil
	}
	if parts := splitGoal(g, splits, depth); len(parts) > 0 {
		for _, part := range parts {
			rest := splits
			if part.bySide {
				rest = splits[2:]
			}
			a, err := v.decide(ctx, part.goal, rest, depth+1)
			if err != nil || !a.none() {
				return a, err
			}
		}
		return Answer{}, nil
	}
	for _, whole := range []bool{true, false} {
		var err error
		if a, err = v.ask(ctx, g, v.q.function.Params, whole, false); err != nil || a.none() || a.metValues() {
			return a, err
		}
	}
	return a, nil
}

type part struct {
	goal   goal
	bySide bool
}

func splitGoal(g goal, splits []side, depth int) []part {
	last := len(g.conditions) - 1
	if broken := alternatives(g.conditions[last]); len(broken) > 1 {
		var out []part
		for _, b := range broken {
			out = append(out, part{goal: goal{append(slices.Clone(g.conditions[:last]), b), g.bound}})
		}
		return out
	}
	if depth >= mostSplits || len(splits) < 2 {
		return nil
	}
	add := func(e Expr) part {
		return part{goal{append([]Expr{e}, g.conditions...), g.bound}, true}
	}
	return []part{add(splits[0].taken), add(Not(splits[0].taken))}
}

func (q *inquiry) byRules(ctx context.Context) (*view, *failure, error) {
	v, err := q.ownRules(ctx)
	if err != nil {
		return nil, nil, err
	}
	tasks, err := v.tasks()
	if err != nil {
		return nil, nil, err
	}
	for _, t := range tasks {
		if q.doing = "checking the rules at "; t.at != nil {
			q.doing += t.at.named()
		} else {
			q.doing = "finding out " + t.real.asks
		}
		a, err := v.decide(ctx, v.assuming(t.goal, t.facts), t.splits, 0)
		if err != nil {
			return nil, nil, err
		}
		if a.none() {
			continue
		}
		if ctx.Err() != nil {
			return nil, nil, errors.New(a.Undecided)
		}
		f, err := q.failed(ctx, t, a)
		return nil, f, err
	}
	return v, nil, nil
}

func (q *inquiry) failed(ctx context.Context, t task, a Answer) (*failure, error) {
	if t.at != nil {
		state, err := q.shownState(ctx, t)
		why := t.told(state)
		if state == "" && a.Undecided != "" && why != t.at.unended() {
			why += ": " + a.Undecided
		}
		return &failure{why: errors.New(why), ruleless: t.real != nil && !t.at.listed}, err
	}
	if a.Found {
		c, found, err := q.anywhere(ctx, 1, q.wants(*t.real))
		if err != nil || found {
			return &failure{input: &c}, err
		}
		return &failure{why: t.real.unshown()}, nil
	}
	return &failure{why: t.real.undecided(a)}, nil
}
