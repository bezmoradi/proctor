package proof

import (
	"fmt"
	"maps"
	"math/big"
	"slices"
)

func (f Function) withGiven(env environment, c Case) environment {
	out := maps.Clone(env)
	for i, p := range f.Params {
		out[asGiven(p.Name)] = exactValue{number: c.Values[i]}
	}
	for i, m := range f.Memories {
		out[asGiven(m.Name)] = newMemory(c.Memories[i])
	}
	if f.Free.Name != "" {
		out[asGiven(f.Free.Name)] = exactValue{number: big.NewInt(c.cells())}
	}
	return out
}

type evaluated struct {
	*view
	env environment
	run *exactRun
}

func (v *view) evaluated(c Case, latest map[int]kept, picks []pick) (*evaluated, error) {
	env := environment{}
	for i, p := range v.q.function.Params {
		env[p.Name] = exactValue{number: c.Values[i]}
	}
	for i, m := range v.q.function.Memories {
		env[m.Name] = newMemory(c.Memories[i])
	}
	if free := v.q.function.Free.Name; free != "" {
		env[free] = exactValue{number: big.NewInt(c.cells())}
	}
	for _, p := range v.points {
		for _, u := range p.changed {
			if now, ok := latest[p.loop.Number].value(u.Name); ok {
				env[p.head[u.Name].Name] = now
			}
		}
	}
	defined := map[string]Expr{}
	for _, d := range v.definitions {
		defined[d.Variable.Name] = d.Value
	}
	e := &evaluated{v, env, &exactRun{defined: defined, known: environment{}}}
	return e, e.pickAsRun(picks)
}

func (e *evaluated) pickAsRun(picks []pick) error {
	for _, a := range e.anys {
		if len(e.points) > 0 {
			for _, p := range picks {
				if p.target == a.target {
					e.env[a.Name] = exactValue{number: p.number}
				}
			}
			continue
		}
		reached, err := e.truth(a.reached)
		if err != nil {
			return err
		}
		if !reached {
			continue
		}
		if len(picks) == 0 || picks[0].target != a.target {
			return fmt.Errorf("the formula lets %s be any where its own steps don't; %s", a.target, ourMistake)
		}
		e.env[a.Name], picks = exactValue{number: picks[0].number}, picks[1:]
	}
	return nil
}

func (e *evaluated) value(x Expr) (exactValue, error) {
	if err := e.q.stopped(); err != nil {
		return exactValue{}, err
	}
	e.run.left = mostEvaluated
	return e.run.value(x, e.env)
}

func (e *evaluated) truth(x Expr) (bool, error) {
	v, err := e.value(x)
	return err == nil && v.number.Sign() != 0, err
}

func (v *view) retrace(s *study) error {
	wrong := func(what string) error {
		return fmt.Errorf("Proctor's formula for a loop and its own steps disagree: for %s, %s; %s", v.q.function.shown(s.input), what, ourMistake)
	}
	at := map[int]*point{}
	for _, p := range v.points {
		at[p.loop.Number] = p
	}
	for _, h := range s.run.heads {
		p := at[h.loop]
		if p == nil {
			return wrong("a loop runs that the formula never reaches")
		}
		place := fmt.Sprintf("before turn %d of the loop %q", h.turn, p.loop.Line)
		reached, vars := p.live, p.start
		if h.turn > 1 {
			if p.again.live == nil {
				return wrong(place + " the formula has no such turn")
			}
			reached, vars = *p.again.live, p.again.vars
		}
		before, err := v.evaluated(s.input, h.latest, s.run.picks[:h.picks])
		if err != nil {
			return err
		}
		held, err := before.truth(reached)
		if err != nil {
			return err
		}
		if !held {
			return wrong(place + " the formula doesn't get there")
		}
		if err := before.sameState(vars, h.whole(), h.top); err != nil {
			return wrong(place + " " + err.Error())
		}
		env, latest := h.whole(), maps.Clone(h.latest)
		latest[h.loop] = h.kept
		now, err := v.evaluated(s.input, latest, s.run.picks[:h.picks])
		if err != nil {
			return err
		}
		if err := now.sameState(p.head, env, h.top); err != nil {
			return wrong(place + " " + err.Error())
		}
		if s.allowed {
			for _, a := range v.assumed[p.facts : p.facts+len(p.own)+len(p.keeps)] {
				held, err := now.truth(a)
				if err != nil {
					return err
				}
				if !held {
					return wrong(place + " a rule that was proven is false")
				}
			}
		}
	}
	return v.sameEnd(s, wrong)
}

func (e *evaluated) sameState(vars map[string]Expr, env environment, size int64) error {
	for _, name := range slices.Sorted(maps.Keys(vars)) {
		real, ok := env[name]
		if !ok {
			continue
		}
		own, err := e.value(vars[name])
		if err != nil {
			return err
		}
		if !own.equals(real, size) {
			return fmt.Errorf("%s has another value", name)
		}
	}
	return nil
}

func (a exactValue) equals(b exactValue, size int64) bool {
	if a.number != nil && b.number != nil {
		return a.number.Cmp(b.number) == 0
	}
	if a.memory.cells == nil || b.memory.cells == nil {
		return false
	}
	return a.memory.sameBelow(size, b.memory) && b.memory.sameBelow(size, a.memory)
}

func (r remembered) sameBelow(size int64, o remembered) bool {
	for at := range r.cells.items {
		if at < 0 || at >= size {
			continue
		}
		m, n := r.item(at), o.item(at)
		if (m == nil) != (n == nil) || m != nil && m.Cmp(n) != 0 {
			return false
		}
	}
	return true
}

func (v *view) sameEnd(s *study, wrong func(string) error) error {
	ways, err := v.waysToEnd(s, wrong)
	if err == nil && ways != 1 {
		err = wrong(fmt.Sprintf("the formula ends in %d ways", ways))
	}
	return err
}

func (v *view) samePath(s *study) error {
	wrong := func(what string) error {
		return fmt.Errorf("Proctor's formulas for one path each and its own steps disagree: for %s, %s; %s", v.q.function.shown(s.input), what, ourMistake)
	}
	whole, err := v.evaluated(s.input, s.run.latest, s.run.picks)
	if err != nil {
		return err
	}
	if longer, err := whole.truth(v.opened()); err != nil || longer {
		return err
	}
	ways := 0
	for _, p := range v.alone {
		more, err := p.waysToEnd(s, wrong)
		if err != nil {
			return err
		}
		ways += more
	}
	if ways != 1 {
		return wrong(fmt.Sprintf("they end in %d ways", ways))
	}
	return nil
}

func (v *view) waysToEnd(s *study, wrong func(string) error) (int, error) {
	end, err := v.evaluated(s.input, s.run.latest, s.run.picks)
	if err != nil {
		return 0, err
	}
	ways := 0
	for _, x := range v.panics {
		held, err := end.truth(x.reached)
		if err != nil {
			return 0, err
		}
		if held {
			ways++
			if s.run.Panic != x.what || s.run.at != x.place {
				return 0, wrong("the formula panics at " + x.place.String())
			}
		}
	}
	for _, o := range v.outs {
		held, err := end.truth(o.reached)
		if err != nil {
			return 0, err
		}
		if !held {
			continue
		}
		if ways++; s.run.Panic != "" {
			return 0, wrong("the formula returns")
		}
		for i, x := range o.values {
			own, err := end.value(x)
			if err != nil {
				return 0, err
			}
			if own.number == nil || own.number.Cmp(s.run.Values[i]) != 0 {
				return 0, wrong(v.q.function.Results[i].Name + " has another value at the end")
			}
		}
		memories := map[string]Expr{}
		for _, m := range v.q.function.Memories {
			memories[m.Name] = o.vars[m.Name]
		}
		if err := end.sameState(memories, s.run.end, s.run.top); err != nil {
			return 0, wrong("at the end " + err.Error())
		}
	}
	return ways, nil
}
