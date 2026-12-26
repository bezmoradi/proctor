package proof

import (
	"errors"
	"fmt"
	"maps"
	"math/big"
	"slices"
)

type Definition struct {
	Variable Variable
	Value    Expr
}

type panicPoint struct {
	reached Expr
	what    string
	place   Place
}

type side struct {
	taken Expr
	place Place
}

type paths struct {
	definitions []Definition
	sides       []side
	edges       []side
	panics      []panicPoint
	returned    Expr
	results     []Expr
}

type state struct {
	live *Expr
	vars map[string]Expr
}

type outcome struct {
	reached Expr
	values  []Expr
	vars    map[string]Expr
}

type walker struct {
	paths
	targets []Variable
	returns []outcome
}

func Unsupported(steps []Step) *Step {
	for i := range steps {
		s := &steps[i]
		if s.Kind == StepUnsupported {
			return s
		}
		parts := [][]Step{s.Then, s.Else, s.Body}
		if s.Loop != nil {
			parts = append(parts, s.Loop.Test, s.Loop.After)
		}
		for _, part := range parts {
			if u := Unsupported(part); u != nil {
				return u
			}
		}
	}
	return nil
}

func walk(f Function) (paths, error) {
	if len(f.Memories)+len(f.Given)+len(f.Returned) > 0 || f.Free.Name != "" {
		return paths{}, errors.New("a list or text isn't supported yet")
	}
	w := &walker{targets: f.Results}
	start := Truth(true)
	st := state{live: &start, vars: map[string]Expr{}}
	for _, p := range f.Params {
		st.vars[p.Name] = Read(p)
	}
	end, err := w.steps(f.Steps, st)
	switch {
	case err != nil:
		return paths{}, err
	case end.live != nil:
		return paths{}, errors.New("the translated function can end without a result")
	}
	w.returned = Truth(false)
	if len(w.returns) > 0 {
		w.returned, w.results = w.join(f.Results, w.returns)
	}
	return w.paths, nil
}

func (w *walker) join(targets []Variable, returns []outcome) (Expr, []Expr) {
	reached := returns[0].reached
	for _, r := range returns[1:] {
		reached = Read(w.define("returned", Either(reached, r.reached)))
	}
	values := make([]Expr, len(targets))
	for i, t := range targets {
		values[i] = w.choose(t.Name, returns, func(r outcome) Expr { return r.values[i] })
	}
	return reached, values
}

func (w *walker) choose(name string, returns []outcome, of func(outcome) Expr) Expr {
	out := of(returns[0])
	for _, r := range returns[1:] {
		if v := of(r); !sameVariable(v, out) {
			out = Read(w.define(name, Apply(OpChoose, v.Type, r.reached, v, out)))
		}
	}
	return out
}

func sameVariable(a, b Expr) bool { return a.Op == OpVar && b.Op == OpVar && a.Name == b.Name }

func (w *walker) define(name string, e Expr) Variable {
	v := Variable{Name: fmt.Sprintf("%s@%d", name, len(w.definitions)), Type: e.Type}
	w.definitions = append(w.definitions, Definition{v, e})
	return v
}

func (w *walker) steps(steps []Step, st state) (state, error) {
	for _, s := range steps {
		if st.live == nil {
			return st, nil
		}
		var err error
		if st, err = w.step(s, st); err != nil {
			return state{}, fmt.Errorf("%s: %w", s.Place, err)
		}
	}
	return st, nil
}

func (w *walker) step(s Step, st state) (state, error) {
	switch s.Kind {
	case StepPanic:
		w.panics = append(w.panics, panicPoint{*st.live, s.What, s.Place})
		return state{}, nil
	case StepAssign:
		values, err := w.values(s, s.Targets, st)
		if err != nil {
			return state{}, err
		}
		for i, t := range s.Targets {
			st.vars[t.Name] = values[i]
		}
		return st, nil
	case StepReturn:
		values, err := w.values(s, w.targets, st)
		if err != nil {
			return state{}, err
		}
		w.returns = append(w.returns, outcome{*st.live, values, st.vars})
		return state{}, nil
	case StepCall:
		return w.call(s, st)
	case StepBranch:
		return w.branch(s, st)
	}
	return state{}, fmt.Errorf("the step %q can't be followed", s.Kind)
}

func (w *walker) values(s Step, targets []Variable, st state) ([]Expr, error) {
	if len(s.Values) != len(targets) {
		return nil, fmt.Errorf("the translated function gives %d values to %d places", len(s.Values), len(targets))
	}
	out := make([]Expr, len(targets))
	for i, t := range targets {
		value, err := typed(s.Values[i], t.Type, st.vars)
		if err != nil {
			return nil, err
		}
		w.watch(value, *st.live, s.Place)
		out[i] = value
	}
	for i, t := range targets {
		out[i] = Read(w.define(t.Name, out[i]))
	}
	return out, nil
}

func (w *walker) call(s Step, st state) (state, error) {
	targets, returns := w.targets, w.returns
	w.targets, w.returns = s.Targets, nil
	end, err := w.steps(s.Body, state{st.live, maps.Clone(st.vars)})
	ends := w.returns
	w.targets, w.returns = targets, returns
	switch {
	case err != nil:
		return state{}, err
	case end.live != nil:
		return state{}, errors.New("the called function can end without a return")
	case len(ends) == 0:
		return state{}, nil
	}
	live, values := w.join(s.Targets, ends)
	after := state{&live, map[string]Expr{}}
	for _, name := range slices.Sorted(maps.Keys(st.vars)) {
		after.vars[name] = w.choose(name, ends, func(r outcome) Expr { return r.vars[name] })
	}
	for i, t := range s.Targets {
		after.vars[t.Name] = values[i]
	}
	return after, nil
}

func (w *walker) branch(s Step, st state) (state, error) {
	cond, err := typed(s.Condition, Bool, st.vars)
	if err != nil {
		return state{}, err
	}
	w.watch(cond, *st.live, s.Place)
	met := Read(w.define("met", cond))
	taken := Read(w.define("then", Both(*st.live, met)))
	skipped := Read(w.define("else", Both(*st.live, Not(met))))
	w.sides = append(w.sides, side{taken, s.Place}, side{skipped, s.Place})
	then, err := w.steps(s.Then, state{&taken, maps.Clone(st.vars)})
	if err != nil {
		return state{}, err
	}
	other, err := w.steps(s.Else, state{&skipped, maps.Clone(st.vars)})
	switch {
	case err != nil:
		return state{}, err
	case then.live == nil:
		return other, nil
	case other.live == nil:
		return then, nil
	}
	live := Read(w.define("joined", Either(*then.live, *other.live)))
	joined := state{&live, map[string]Expr{}}
	for _, name := range slices.Sorted(maps.Keys(st.vars)) {
		a, b := then.vars[name], other.vars[name]
		if sameVariable(a, b) {
			joined.vars[name] = a
			continue
		}
		joined.vars[name] = Read(w.define(name, Apply(OpChoose, a.Type, *then.live, a, b)))
	}
	return joined, nil
}

func (w *walker) watch(e Expr, live Expr, at Place) {
	reach := func(cond Expr) { w.edges = append(w.edges, side{Both(live, cond), at}) }
	switch e.Op {
	case OpDiv, OpRem:
		x, y := e.Args[0], e.Args[1]
		if y.Op != OpConst {
			reach(Apply(OpEq, Bool, y, Const(y.Type, new(big.Int))))
		}
		reach(Both(farHalf(x), Not(farHalf(y))))
		if x.Type.Signed && y.Op != OpConst {
			least, _ := limits(x.Type)
			reach(Both(Apply(OpEq, Bool, x, Const(x.Type, least)), Apply(OpEq, Bool, y, Const(y.Type, big.NewInt(-1)))))
		}
	case OpShl, OpShr:
		if count := e.Args[1]; count.Type.Signed && count.Op != OpConst {
			reach(Apply(OpLt, Bool, count, Const(count.Type, new(big.Int))))
		}
	}
	for _, a := range e.Args {
		w.watch(a, live, at)
	}
}

func farHalf(x Expr) Expr {
	if x.Type.Signed {
		return Apply(OpLt, Bool, x, Const(x.Type, new(big.Int)))
	}
	_, most := limits(x.Type)
	return Apply(OpLt, Bool, Const(x.Type, new(big.Int).Rsh(most, 1)), x)
}

func typed(e Expr, t Type, vars map[string]Expr) (Expr, error) {
	if e.Type != t {
		return Expr{}, errors.New("the translated value has another type than its place")
	}
	return resolve(e, vars)
}

func resolve(e Expr, vars map[string]Expr) (Expr, error) {
	if e.Op == OpVar {
		v, ok := vars[e.Name]
		if !ok || v.Type != e.Type {
			return Expr{}, fmt.Errorf("the translated function reads %s before it has a value", e.Name)
		}
		return v, nil
	}
	args := make([]Expr, len(e.Args))
	for i, a := range e.Args {
		r, err := resolve(a, vars)
		if err != nil {
			return Expr{}, err
		}
		args[i] = r
	}
	e.Args = args
	return e, nil
}
