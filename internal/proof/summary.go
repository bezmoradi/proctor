package proof

import (
	"fmt"
	"maps"
	"slices"
)

type point struct {
	*plan
	number  int
	live    Expr
	start   map[string]Expr
	facts   int
	head    map[string]Expr
	inside  Expr
	again   state
	through int
	changed []Variable
	sides   [2]int
}

func laterLoop(a, b *point) *point {
	if a == nil || b != nil && b.number > a.number {
		return b
	}
	return a
}

func targets(steps []Step) []Variable {
	var out []Variable
	anyStep(steps, func(s Step) bool {
		for _, t := range s.Targets {
			if !slices.ContainsFunc(out, func(v Variable) bool { return v.Name == t.Name }) {
				out = append(out, t)
			}
		}
		return false
	})
	return out
}

func (p *paths) atLoop(vars map[string]Expr) map[string]Expr {
	out := maps.Clone(vars)
	for name, e := range p.caller {
		out[asGiven(name)] = e
	}
	return out
}

const atEntry = "entry of "

func (p *point) withEntry(values map[string]Expr) map[string]Expr {
	for _, v := range p.changed {
		values[atEntry+v.Name] = p.start[v.Name]
	}
	return values
}

func (w *walker) summary(s Step, st state) (state, error) {
	plan := w.plans[s.Loop.Number]
	if plan == nil {
		return state{}, fmt.Errorf("the loop %q has no plan; %s", s.Loop.Line, ourMistake)
	}
	p := &point{plan: plan, number: len(w.points), live: *st.live, start: maps.Clone(st.vars), facts: len(w.assumed)}
	w.points = append(w.points, p)
	p.changed = slices.DeleteFunc(slices.Clone(plan.assigned), func(v Variable) bool {
		_, known := st.vars[v.Name]
		return !known
	})
	p.head = maps.Clone(st.vars)
	for _, v := range p.changed {
		fresh := Variable{Name: fmt.Sprintf("%s at loop %d", v.Name, p.number), Type: v.Type}
		w.unknown = append(w.unknown, fresh)
		p.head[v.Name] = Read(fresh)
	}
	if err := w.assume(p); err != nil {
		return state{}, err
	}
	outer := w.exits
	defer func() { w.exits = outer }()
	w.exits = nil
	head := st.on(p.live)
	head.vars, head.loop = maps.Clone(p.head), p
	head, err := w.steps(s.Loop.Test, head)
	if err != nil {
		return state{}, err
	}
	if head.live == nil {
		p.inside = Truth(false)
		return state{}, nil
	}
	cond, err := typed(s.Condition, Bool, head.vars)
	if err != nil {
		return state{}, err
	}
	w.watch(cond, head, s.Place)
	if err := w.choices(s.Condition, head, s.Place); err != nil {
		return state{}, err
	}
	met := w.name("met", cond)
	var ends []state
	if p.inside = *head.live; !isTrue(met) {
		var skipped Expr
		p.inside, skipped = w.fork(met, head, s.Place)
		ends = append(ends, head.on(skipped))
	}
	left := &exits{}
	w.exits = left
	p.sides[0] = len(w.sides)
	body, err := w.steps(s.Body, head.on(p.inside))
	if err != nil {
		return state{}, err
	}
	p.sides[1] = len(w.sides)
	w.exits = nil
	if p.again, err = w.steps(s.Loop.After, w.mergeAll(append(left.continues, body))); err != nil {
		return state{}, err
	}
	p.through = len(w.assumed)
	out := w.mergeAll(append(ends, left.breaks...))
	if out.live != nil {
		out.loop = laterLoop(out.loop, p)
	}
	return out, nil
}

func (w *walker) assume(p *point) error {
	values := p.withEntry(w.atLoop(p.head))
	rules := slices.Clone(p.own)
	for _, r := range p.keeps {
		rules = append(rules, r.expr)
	}
	for _, r := range rules {
		held, err := resolve(r, values)
		if err != nil {
			return err
		}
		if held = simplify(held, w.stores); !isTrue(p.live) {
			held = Either(Not(p.live), held)
		}
		w.assumed = append(w.assumed, held)
	}
	return nil
}
