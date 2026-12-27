package proof

import (
	"errors"
	"maps"
	"slices"
)

const mostTurns = 64

type following struct {
	fold    bool
	each    int
	fixed   map[string]Expr
	plans   map[int]*plan
	rules   map[int]*plan
	taken   []bool
	stopped stopping
}

type turnHead struct {
	*plan
	live   Expr
	vars   map[string]Expr
	inside Expr
	last   *turnHead
}

type exits struct {
	breaks, continues []state
}

func (h following) given(f Function) map[string]Expr {
	out := map[string]Expr{}
	for _, v := range slices.Concat(f.inputs(), f.Memories) {
		out[v.Name] = Read(v)
		if fixed, ok := h.fixed[v.Name]; ok {
			out[v.Name] = fixed
		}
	}
	return out
}

func (w *walker) name(name string, e Expr) Expr {
	if !w.fold {
		return Read(w.define(name, e))
	}
	if e = simplify(e, w.stores); e.Op == OpConst || e.Op == OpVar {
		return e
	}
	v := w.define(name, e)
	if e.Type.Memory {
		w.stores.memories[v.Name] = e
	}
	return Read(v)
}

func (x *exits) leave(kind StepKind, st state) error {
	switch {
	case x == nil:
		return flawed("the translated function leaves a loop it isn't in")
	case kind == StepBreak:
		x.breaks = append(x.breaks, st)
	default:
		x.continues = append(x.continues, st)
	}
	return nil
}

func (w *walker) loop(s Step, st state) (state, error) {
	if s.Loop == nil || !w.fold {
		return state{}, errors.New("a loop can't be followed here")
	}
	if w.plans != nil {
		return w.summary(s, st)
	}
	outer, outerTurn := w.exits, w.turn
	defer func() { w.exits, w.turn = outer, outerTurn }()
	var ends []state
	var last *turnHead
	for turn := 0; ; turn++ {
		if rules := w.rules[s.Loop.Number]; st.live != nil && rules != nil && len(rules.rules()) > 0 {
			last = &turnHead{plan: rules, live: *st.live, vars: maps.Clone(st.vars), last: last}
			w.heads = append(w.heads, last)
		}
		w.exits, w.turn = nil, turn+1
		var err error
		if st, err = w.steps(s.Loop.Test, st); err != nil {
			return state{}, err
		}
		if st.live == nil {
			break
		}
		cond, err := typed(s.Condition, Bool, st.vars)
		if err != nil {
			return state{}, err
		}
		w.watch(cond, st, s.Place)
		met, taken := w.name("met", cond), *st.live
		if met.Op != OpConst {
			var skipped Expr
			taken, skipped = w.fork(met, st, s.Place)
			enters, one := w.onlyWay()
			if !one || !enters {
				ends = append(ends, st.on(skipped))
			}
			if one && !enters {
				break
			}
		} else if met.Number.Sign() == 0 {
			ends = append(ends, st)
			break
		}
		counted := met.Op == OpConst && s.Condition.Op != OpConst
		if w.copies >= mostTurns || !counted && turn >= w.each {
			w.open = append(w.open, taken)
			break
		}
		w.copies++
		if last != nil {
			last.inside = taken
		}
		left := &exits{}
		w.exits = left
		inside := st.on(taken)
		body, err := w.steps(s.Body, inside)
		if err != nil {
			return state{}, err
		}
		ends = append(ends, left.breaks...)
		w.exits = nil
		if st, err = w.steps(s.Loop.After, w.mergeAll(append(left.continues, body))); err != nil {
			return state{}, err
		}
	}
	return w.mergeAll(ends), nil
}

func (w *walker) mergeAll(all []state) state {
	out := state{}
	for _, st := range all {
		out = w.merge(st, out)
	}
	return out
}

func (f Function) inputs() []Variable {
	if f.Free.Name == "" {
		return f.Params
	}
	return append(slices.Clip(f.Params), f.Free)
}

func (f Function) loops() bool {
	return anyStep(f.Steps, func(s Step) bool { return s.Kind == StepLoop })
}

func (f Function) plain() bool {
	return len(f.Memories) == 0 && !anyStep(f.Steps, func(s Step) bool { return s.Kind == StepLoop || s.Kind == StepAny || s.Kind == StepFirst })
}

func anyStep(steps []Step, is func(Step) bool) bool {
	return slices.ContainsFunc(steps, func(s Step) bool {
		return is(s) || slices.ContainsFunc(s.parts(), func(part []Step) bool { return anyStep(part, is) })
	})
}

func (s Step) parts() [][]Step {
	out := [][]Step{s.Then, s.Else, s.Body}
	if s.Loop != nil {
		out = append(out, s.Loop.Test, s.Loop.After)
	}
	return out
}
