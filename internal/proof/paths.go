package proof

import (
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
	or      string
	place   Place
	loop    *point
	facts   int
}

type visit struct {
	place Place
	yes   bool
	turn  int
	of    *Expr
}

type side struct {
	taken Expr
	visit
	grows bool
}

type paths struct {
	definitions []Definition
	sides       []side
	settled     []side
	edges       []side
	panics      []panicPoint
	gaps        []panicPoint
	large       []panicPoint
	called      []panicPoint
	returned    Expr
	results     []Expr
	ways        []Expr
	ends        map[string]Expr
	open        []Expr
	stores      stores
	points      []*point
	heads       []*turnHead
	outs        []outcome
	unknown     []Variable
	forks       int
	anys        []anyPoint
	assumed     []Expr
	caller      map[string]Expr
}

type anyPoint struct {
	Variable
	target  string
	reached Expr
}

type state struct {
	live *Expr
	vars map[string]Expr
	loop *point
}

type outcome struct {
	reached Expr
	values  []Expr
	vars    map[string]Expr
	loop    *point
}

type walker struct {
	paths
	following
	by      string
	targets []Variable
	returns []outcome
	exits   *exits
	copies  int
	turn    int
}

func Unsupported(steps []Step) *Step {
	for i := range steps {
		s := &steps[i]
		if s.Kind == StepUnsupported {
			return s
		}
		for _, part := range s.parts() {
			if u := Unsupported(part); u != nil {
				return u
			}
		}
	}
	return nil
}

func walk(f Function, how following) (paths, error) {
	w := &walker{following: how, by: f.By, targets: f.Results}
	w.stores = stores{map[string]Expr{}, how.stopped}
	w.caller = how.given(f)
	start := Truth(true)
	st := state{live: &start, vars: maps.Clone(w.caller)}
	end, err := w.steps(f.Steps, st)
	switch {
	case err != nil:
		return paths{}, err
	case end.live != nil:
		return paths{}, unended(f.Steps, noResult)
	}
	w.returned, w.outs = Truth(false), w.returns
	if len(w.returns) > 0 {
		w.returned, w.results = w.join(f.Results, w.returns)
		w.ends = map[string]Expr{}
		for _, m := range f.Memories {
			w.ends[m.Name] = w.choose(m.Name, w.returns, func(r outcome) Expr { return r.vars[m.Name] })
		}
		for _, r := range w.returns {
			w.ways = append(w.ways, r.reached)
		}
	}
	return w.paths, nil
}

func (w *walker) join(targets []Variable, returns []outcome) (Expr, []Expr) {
	reached := returns[0].reached
	for _, r := range returns[1:] {
		reached = w.name("returned", Either(reached, r.reached))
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
		if v := of(r); !sameValue(v, out) {
			out = w.name(name, Apply(OpChoose, v.Type, r.reached, v, out))
		}
	}
	return out
}

func sameValue(a, b Expr) bool {
	switch {
	case a.Op != b.Op || a.Type != b.Type:
		return false
	case a.Op == OpVar:
		return a.Name == b.Name
	}
	return a.Op == OpConst && a.Number.Cmp(b.Number) == 0
}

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
		if err := w.stopped(); err != nil {
			return state{}, err
		}
		var err error
		if st, err = w.step(s, st); err != nil {
			return state{}, placed(s.Place, err)
		}
	}
	return st, nil
}

func (w *walker) step(s Step, st state) (state, error) {
	switch s.Kind {
	case StepPanic:
		w.panics = append(w.panics, panicPoint{*st.live, s.What, s.Or, s.Place, st.loop, len(w.assumed)})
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
		w.returns = append(w.returns, outcome{*st.live, values, st.vars, st.loop})
		return state{}, nil
	case StepAny, StepRoom:
		return w.any(s, st)
	case StepFirst:
		return w.first(s, st)
	case StepCall:
		return w.call(s, st)
	case StepLarge:
		return st, w.makesLarge(s, st)
	case StepCalled:
		return st, w.callsOutside(s, st)
	case StepWatch, StepWatchRoom, StepWatchBranch:
		return st, w.watched(s, st)
	case StepBranch:
		return w.branch(s, st)
	case StepLoop:
		return w.loop(s, st)
	case StepBreak, StepContinue:
		return state{}, w.exits.leave(s.Kind, st)
	}
	return state{}, fmt.Errorf("the step %q can't be followed", s.Kind)
}

func (w *walker) any(s Step, st state) (state, error) {
	target, err := s.opened()
	if err == nil && target.Type != address {
		err = flawed("the translated function lets something other than one number be any")
	}
	if err != nil {
		return state{}, err
	}
	least, most := target, target
	least.Name, most.Name = "least "+target.Name, "most "+target.Name
	ends, err := w.values(s, []Variable{least, most}, st)
	if err != nil {
		return state{}, err
	}
	free := s.firstFree()
	if s.Kind == StepRoom {
		if free, err = resolve(free, st.vars); err != nil {
			return state{}, err
		}
	}
	s.Values = ends
	limited, missing := s.ranged(free)
	ends[1] = w.name("room for "+target.Name, limited.Values[1])
	w.addGap(missing, st, s.Place)
	if sameValue(ends[0], ends[1]) {
		w.opened(s, target, free, ends[0], st)
		return st, nil
	}
	v := w.unknownFor(target, *st.live)
	between := Both(Apply(OpLe, Bool, ends[0], v), Apply(OpLe, Bool, v, ends[1]))
	live := w.name("possible", Both(*st.live, between))
	st.live = &live
	w.opened(s, target, free, v, st)
	return st, nil
}

func (w *walker) unknownFor(target Variable, live Expr) Expr {
	v := anyPoint{Variable{Name: fmt.Sprintf("%s, any %d", target.Name, len(w.anys)), Type: target.Type}, target.Name, live}
	w.anys, w.unknown = append(w.anys, v), append(w.unknown, v.Variable)
	return Read(v.Variable)
}

func (w *walker) first(s Step, st state) (state, error) {
	target, none, err := s.sought()
	if err != nil {
		return state{}, err
	}
	none, err = typed(none, Bool, st.vars)
	if err != nil {
		return state{}, err
	}
	w.watch(none, st, s.Place)
	bound, to := none.Args[0], none.Args[2]
	at := w.unknownFor(target, *st.live)
	within := Both(Apply(OpLe, Bool, numberOf(0), at), Apply(OpLe, Bool, at, to))
	here := Either(Apply(OpEq, Bool, at, to), Not(replaced(none.Args[3], bound.Name, at)))
	before := Apply(OpEvery, Bool, bound, none.Args[1], at, none.Args[3])
	live := w.name("first", Both(*st.live, Both(within, Both(here, before))))
	st.live, st.vars[target.Name] = &live, at
	return st, nil
}

func (w *walker) opened(s Step, target Variable, free, size Expr, st state) {
	if s.Kind == StepRoom {
		first := s.Targets[2]
		st.vars[s.Targets[0].Name] = free
		st.vars[first.Name] = w.name(first.Name, Apply(OpAdd, address, free, size))
	}
	st.vars[target.Name] = size
}

func (w *walker) values(s Step, targets []Variable, st state) ([]Expr, error) {
	if len(s.Values) != len(targets) {
		return nil, flawed("the translated function gives %d values to %d places", len(s.Values), len(targets))
	}
	out := make([]Expr, len(targets))
	for i, t := range targets {
		value, err := typed(s.Values[i], t.Type, st.vars)
		if err != nil {
			return nil, err
		}
		w.watch(value, st, s.Place)
		if err := w.choices(s.Values[i], st, s.Place); err != nil {
			return nil, err
		}
		out[i] = value
	}
	for i, t := range targets {
		out[i] = w.name(t.Name, out[i])
	}
	return out, nil
}

func (w *walker) call(s Step, st state) (state, error) {
	targets, returns, exits, turn := w.targets, w.returns, w.exits, w.turn
	w.targets, w.returns, w.exits = s.Targets, nil, nil
	end, err := w.steps(s.Body, st.on(*st.live))
	ends := w.returns
	w.targets, w.returns, w.exits, w.turn = targets, returns, exits, turn
	switch {
	case err != nil:
		return state{}, err
	case end.live != nil:
		return state{}, unended(s.Body, noReturn)
	case len(ends) == 0:
		return state{}, nil
	}
	live, values := w.join(s.Targets, ends)
	after := state{&live, map[string]Expr{}, nil}
	for _, r := range ends {
		after.loop = laterLoop(after.loop, r.loop)
	}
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
	w.watch(cond, st, s.Place)
	if err := w.choices(s.Condition, st, s.Place); err != nil {
		return state{}, err
	}
	met := w.name("met", cond)
	if met.Op == OpConst {
		w.settled = append(w.settled, side{taken: *st.live, place: s.Place, yes: !isZero(met), turn: w.turn})
		if met.Number.Sign() != 0 {
			return w.steps(s.Then, st)
		}
		return w.steps(s.Else, st)
	}
	taken, skipped := w.fork(met, st, s.Place)
	last := w.sides[len(w.sides)-2:]
	last[0].grows, last[1].grows = growsList(s.Then), growsList(s.Else)
	if then, one := w.onlyWay(); one && then {
		return w.steps(s.Then, st.on(taken))
	} else if one {
		return w.steps(s.Else, st.on(skipped))
	}
	then, err := w.steps(s.Then, st.on(taken))
	if err != nil {
		return state{}, err
	}
	other, err := w.steps(s.Else, st.on(skipped))
	if err != nil {
		return state{}, err
	}
	return w.merge(then, other), nil
}

func (w *walker) onlyWay() (yes, one bool) {
	if w.forks++; w.forks > len(w.taken) {
		return false, false
	}
	return w.taken[w.forks-1], true
}

func growsList(steps []Step) bool {
	return slices.ContainsFunc(steps, func(s Step) bool { return s.Kind == StepRoom || s.Kind == StepAny })
}

func (st state) on(live Expr) state { return state{&live, maps.Clone(st.vars), st.loop} }

func (w *walker) fork(met Expr, st state, at Place) (taken, skipped Expr) {
	taken, skipped = w.name("then", Both(*st.live, met)), w.name("else", Both(*st.live, Not(met)))
	w.sides = append(w.sides, side{taken: taken, place: at, yes: true, turn: w.turn}, side{taken: skipped, place: at, turn: w.turn})
	return taken, skipped
}

func (w *walker) merge(then, other state) state {
	switch {
	case then.live == nil:
		return other
	case other.live == nil:
		return then
	}
	live := w.name("joined", Either(*then.live, *other.live))
	joined := state{&live, map[string]Expr{}, laterLoop(then.loop, other.loop)}
	for _, name := range slices.Sorted(maps.Keys(then.vars)) {
		a, b := then.vars[name], other.vars[name]
		if b.Op == "" {
			continue
		}
		if sameValue(a, b) {
			joined.vars[name] = a
			continue
		}
		joined.vars[name] = w.name(name, Apply(OpChoose, a.Type, *then.live, a, b))
	}
	return joined
}

func (w *walker) watch(e Expr, st state, at Place) {
	w.findGaps(e, st, at)
	w.findEdges(e, *st.live, at)
}

func (w *walker) findEdges(e Expr, live Expr, at Place) {
	reach := func(cond Expr) { w.edges = append(w.edges, side{taken: Both(live, cond), place: at}) }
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
		w.findEdges(a, live, at)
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
		return Expr{}, flawed("the translated value has another type than its place")
	}
	return resolve(e, vars)
}

func resolve(e Expr, vars map[string]Expr) (Expr, error) {
	if e.Op == OpVar {
		v, ok := vars[e.Name]
		if !ok || v.Type != e.Type {
			return Expr{}, flawed("the translated function reads %s before it has a value", e.Name)
		}
		return v, nil
	}
	if e.Op == OpEvery {
		vars = maps.Clone(vars)
		vars[e.Args[0].Name] = e.Args[0]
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
