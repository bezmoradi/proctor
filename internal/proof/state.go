package proof

import (
	"context"
	"fmt"
	"math/big"
	"slices"
)

func (p *point) shownHead(f Function, env environment, size int64, withCounter bool) ([]Input, error) {
	numbers, memories := map[string]*big.Int{}, make([]Memory, len(f.Memories))
	for name, v := range env {
		if v.number != nil {
			numbers[name] = v.number
		}
	}
	for i, m := range f.Memories {
		memories[i] = make(Memory, size)
		for at := range memories[i] {
			if memories[i][at] = env[m.Name].memory.item(int64(at)); memories[i][at] == nil {
				return nil, fmt.Errorf("a state of the loop %q holds no item %d; %s", p.loop.Line, at, ourMistake)
			}
		}
	}
	isChanged := func(name string) bool {
		return slices.ContainsFunc(p.changed, func(v Variable) bool { return v.Name == name })
	}
	var out, counter []Input
	for _, v := range p.loop.Variables {
		n, known := numbers[v.Name]
		at := slices.IndexFunc(p.loop.Lists, func(l List) bool { return l.has(v.Name) })
		switch {
		case !known:
			return nil, fmt.Errorf("a state of the loop %q holds no %s; %s", p.loop.Line, v.Name, ourMistake)
		case at >= 0:
			l := p.loop.Lists[at]
			if l.Start == v.Name && (isChanged(l.Start) || isChanged(l.Length) || !l.isText() && (isChanged(l.Capacity) || isChanged(l.Set))) {
				out = append(out, Input{l.Name, l.fill(numbers, l.cut(numbers, f, memories), f.Memories).String()})
			}
		case !isChanged(v.Name) || v.Unnamed:
		case v.Name == p.counter():
			counter = append(counter, Input{turnsTold, valueText(v, n)})
		default:
			out = append(out, Input{v.told(), valueText(v, n)})
		}
	}
	if withCounter {
		out = append(out, counter...)
	}
	return out, nil
}

const turnsTold = "turns"

func (q *inquiry) shownInput(c Case, p *point) []Input {
	out := q.function.shownGiven(c)
	for i, in := range out {
		if slices.ContainsFunc(p.changed, func(v Variable) bool {
			return v.Name == in.Name || slices.ContainsFunc(q.function.Given, func(l List) bool { return l.Name == in.Name && l.has(v.Name) })
		}) {
			out[i].Name = asGiven(in.Name)
		}
	}
	return out
}

type wide int

const (
	allSmall wide = iota
	turnSmall
	allSizes
)

func (q *inquiry) shownState(ctx context.Context, t task) (string, error) {
	for w := allSmall; w <= allSizes; w++ {
		for level := range int64(searchLength + 1) {
			for _, s := range q.shapes(level) {
				told, err := q.stateOf(ctx, t, s, w)
				if err != nil || told != "" {
					return told, err
				}
			}
		}
	}
	return "", nil
}

func (q *inquiry) stateOf(ctx context.Context, t task, s shape, w wide) (string, error) {
	fixed, cells := q.ground(s)
	v, err := q.view(s, following{fixed: fixed, plans: q.plans}, cells)
	if err != nil {
		return "", err
	}
	tasks, err := v.tasks()
	if err != nil {
		return "", err
	}
	for _, same := range tasks {
		if same.at == nil || same.told("") != t.told("") {
			continue
		}
		if told, err := v.stateFor(ctx, same, w); err != nil || told != "" {
			return told, err
		}
	}
	return "", nil
}

func (v *view) stateFor(ctx context.Context, t task, w wide) (string, error) {
	f, s := v.q.function, &speller{stores: v.stores}
	g := v.assuming(t.goal, t.facts)
	plain := g.conditions
	g.conditions = nil
	for _, c := range plain {
		g.conditions = append(g.conditions, s.spell(c))
	}
	g.conditions = append(g.conditions, s.limits...)
	exact := slices.Concat(slices.DeleteFunc(slices.Clone(plain), overValues), g.conditions)
	if w == allSmall {
		g.conditions = append(g.conditions, v.q.small(v.cells, 0)...)
	}
	wanted := slices.Concat(f.Params, g.bound)
	var memories []Variable
	for _, u := range v.unknown {
		if u.Type.Memory {
			memories = append(memories, u)
			continue
		}
		wanted = append(wanted, u)
		if w != allSizes && !u.Type.IsBool() {
			g.conditions = append(g.conditions, Apply(OpLe, Bool, Const(u.Type, new(big.Int)), Read(u)), Apply(OpLe, Bool, Read(u), Const(u.Type, big.NewInt(smallMost))))
		}
	}
	var a Answer
	for _, whole := range []bool{false, true} {
		var err error
		if a, err = v.ask(ctx, g, wanted, whole, true); err != nil || a.none() {
			return "", err
		}
		if a.Found {
			break
		}
	}
	if !a.Found {
		return "", nil
	}
	own := len(f.Memories)
	c := v.whole(Case{Values: a.Values[:len(f.Params)], Memories: a.Memories[:min(own, len(a.Memories))]})
	at := v.evaluated(c, nil)
	for i, u := range wanted[len(f.Params):] {
		at.env[u.Name] = exactValue{number: a.Values[len(f.Params)+i]}
	}
	for i, m := range memories {
		at.env[m.Name] = newMemory(a.Memories[own+i])
	}
	for _, e := range exact {
		if held, err := at.truth(e); err != nil || !held {
			return "", fmt.Errorf("Z3 found a state of the loop %q that isn't one by exact arithmetic, for %s; %s", t.at.loop.Line, f.shown(c), ourMistake)
		}
	}
	env := environment{}
	for name, e := range t.state {
		if e.Type.Memory || slices.ContainsFunc(t.at.loop.Variables, func(v Variable) bool { return v.Name == name }) {
			now, err := at.value(e)
			if err != nil {
				return "", err
			}
			env[name] = now
		}
	}
	shown, err := t.at.shownHead(f, env, v.cells, true)
	return toldInputs(append(v.q.shownInput(c, t.at), shown...)), err
}

func overValues(e Expr) bool {
	return e.Op == OpEvery && len(e.Args) == 2 || slices.ContainsFunc(e.Args, overValues)
}
