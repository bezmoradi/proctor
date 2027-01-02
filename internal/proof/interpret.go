package proof

import (
	"errors"
	"fmt"
	"maps"
	"math/big"
	"slices"
)

const (
	mostRun       = 50_000
	mostEvaluated = 10 * mostRun
	mostHeads     = mostTurns
)

var (
	errTooLong  = errors.New("it runs longer than Proctor follows one input")
	errTooLarge = fmt.Errorf("it makes a longer list than Proctor gives one input: %w", errTooLong)

	errNothingThere = errors.New("where nothing is")
)

type environment map[string]exactValue

type exactRun struct {
	stopped  stopping
	left     int
	memories []Variable
	size     int64
	turns    []Turn
	watched  []Watch
	longest  int
	visits   map[visit]bool
	turn     int
	at       Place
	heads    []head
	latest   map[int]kept
	repeated map[int]int
	defined  map[string]Expr
	known    environment
	picker   picker
	picks    []pick
	held     []Item
	top      int64
	outside  []calledAt
}

type kept struct {
	entry   environment
	changed environment
}

func (env environment) since(entry environment) kept {
	k := kept{entry: entry, changed: environment{}}
	for name, v := range env {
		if before, ok := entry[name]; !ok || before != v {
			k.changed[name] = v
		}
	}
	return k
}

func (k kept) value(name string) (exactValue, bool) {
	if v, ok := k.changed[name]; ok {
		return v, true
	}
	v, ok := k.entry[name]
	return v, ok
}

func (k kept) whole() environment {
	out := maps.Clone(k.entry)
	maps.Copy(out, k.changed)
	return out
}

type head struct {
	loop, turn int
	ran        bool
	kept
	latest map[int]kept
	picks  int
	top    int64
}

type ending struct {
	kind   StepKind
	values []exactValue
	env    environment
	what   string
	or     string
	at     Place
}

type followed struct {
	Outcome
	or      string
	at      Place
	longest int
	visits  []visit
	heads   []head
	latest  map[int]kept
	turns   map[int]int
	picks   []pick
	top     int64
	end     environment
	outside []calledAt
}

func (f Function) follow(stopped stopping, c Case, most int, picker picker) (followed, error) {
	env := environment{}
	for i, p := range f.Params {
		env[p.Name] = exactValue{number: c.Values[i]}
	}
	for i, m := range f.Memories {
		env[m.Name] = newMemory(c.Memories[i])
	}
	size := c.cells()
	if f.Free.Name != "" {
		env[f.Free.Name] = exactValue{number: big.NewInt(size)}
	}
	r := &exactRun{stopped: stopped, left: most, memories: f.Memories, size: size, visits: map[visit]bool{}, latest: map[int]kept{}, repeated: map[int]int{}, picker: picker, held: f.addressed(), top: size}
	end, err := r.steps(f.Steps, env)
	if err != nil {
		return followed{}, err
	}
	out := followed{Turns: r.turns, Watched: r.watched, longest: r.longest, visits: slices.AppendSeq(make([]visit, 0, len(r.visits)), maps.Keys(r.visits)), heads: r.heads, latest: r.latest, turns: r.repeated, picks: r.picks, top: r.top, outside: r.outside}
	switch end.kind {
	case StepPanic:
		out.Panic, out.or, out.at = end.what, end.or, end.at
		return out, nil
	case StepReturn:
	default:
		return followed{}, unended(f.Steps, noResult)
	}
	if len(end.values) != len(f.Results) {
		return followed{}, flawed("the translated function returns another number of values than it says")
	}
	out.end = end.env
	final := maps.Clone(end.env)
	for i, p := range f.Params {
		final[p.Name] = exactValue{number: c.Values[i]}
	}
	for i, v := range f.Results {
		final[v.Name] = end.values[i]
	}
	out.Seen, err = r.seen(final, f.Results, f.Returned)
	return out, err
}

func (c Case) cells() int64 {
	if len(c.Memories) == 0 {
		return 0
	}
	return int64(len(c.Memories[0]))
}

func (env environment) number(name string) (*big.Int, error) {
	if v, ok := env[name]; ok && v.number != nil {
		return v.number, nil
	}
	return nil, flawed("the translated function reads %s before it has a value", name)
}

func (r *exactRun) seen(env environment, vars []Variable, lists []List) (Seen, error) {
	var out Seen
	for _, v := range vars {
		n, err := env.number(v.Name)
		if err != nil {
			return Seen{}, err
		}
		out.Values = append(out.Values, n)
	}
	for _, l := range lists {
		start, err := env.number(l.Start)
		if err != nil {
			return Seen{}, err
		}
		length, err := env.number(l.Length)
		if err != nil {
			return Seen{}, err
		}
		if r.left -= int(length.Int64()); r.left < 0 {
			return Seen{}, errTooLong
		}
		leaves, err := l.leaves(start.Int64(), length.Int64(), env.item)
		if err != nil {
			return Seen{}, err
		}
		for k, x := range leaves {
			out.Items = append(out.Items, x.seen(l.Items[k])...)
		}
	}
	for _, m := range r.memories {
		cells := make(Memory, r.size)
		for i := range cells {
			cells[i] = env[m.Name].memory.item(int64(i))
		}
		out.Memories = append(out.Memories, cells)
	}
	r.hideAddresses(out.Memories)
	return out, nil
}

func (r *exactRun) hideAddresses(memories []Memory) {
	cells := func(name string) Memory {
		return memories[slices.IndexFunc(r.memories, func(m Variable) bool { return m.Name == name })]
	}
	for _, item := range r.held {
		starts := cells(item.Memory)
		for i, start := range starts {
			switch {
			case item.isText() || start == nil || cells(item.Capacity)[i].Sign() == 0:
				starts[i] = nil
			case start.Cmp(big.NewInt(r.size)) >= 0:
				starts[i], cells(item.Capacity)[i] = big.NewInt(-1), nil
			}
		}
	}
}

func (env environment) item(memory string, at int64) (*big.Int, error) {
	m := env[memory].memory
	if m.cells == nil {
		return nil, flawed("the translated function reads the memory %s before it has a value", memory)
	}
	if n := m.item(at); n != nil {
		return n, nil
	}
	return nil, flawed("the translated function reads the memory %s at %d, %w", memory, at, errNothingThere)
}

func (r *exactRun) steps(steps []Step, env environment) (ending, error) {
	for _, s := range steps {
		if r.stopped.met() {
			return ending{}, errInterrupted
		}
		end, err := r.step(s, env)
		if err != nil {
			return ending{}, placed(s.Place, err)
		}
		if end.kind != "" {
			return end, nil
		}
	}
	return ending{}, nil
}

func (r *exactRun) step(s Step, env environment) (ending, error) {
	r.at = s.Place
	switch s.Kind {
	case StepPanic:
		return ending{kind: StepPanic, what: s.What, or: s.Or, at: s.Place}, nil
	case StepBreak, StepContinue:
		return ending{kind: s.Kind}, nil
	case StepAssign, StepReturn:
		values, err := r.values(s.Values, env)
		if err != nil {
			return ending{}, err
		}
		if s.Kind == StepReturn {
			return ending{kind: StepReturn, values: values, env: env}, nil
		}
		return ending{}, env.assign(s.Targets, values)
	case StepAny, StepRoom:
		return ending{}, r.any(s, env)
	case StepFirst:
		return ending{}, r.first(s, env)
	case StepLarge:
		return ending{}, nil
	case StepCalled:
		r.callsOutside(s, env)
		return ending{}, nil
	case StepWatch, StepWatchRoom, StepWatchBranch:
		return ending{}, r.watch(s, env)
	case StepBranch:
		return r.branch(s, env)
	case StepCall:
		return r.call(s, env)
	case StepLoop:
		return r.loop(s, env)
	}
	return ending{}, fmt.Errorf("the step %q can't be followed", s.Kind)
}

func (env environment) assign(targets []Variable, values []exactValue) error {
	if len(targets) != len(values) {
		return flawed("the translated function gives %d values to %d places", len(values), len(targets))
	}
	for i, t := range targets {
		env[t.Name] = values[i]
	}
	return nil
}

func (r *exactRun) branch(s Step, env environment) (ending, error) {
	met, err := r.met(s.Condition, s.Place, env)
	if err != nil {
		return ending{}, err
	}
	if met {
		return r.steps(s.Then, env)
	}
	return r.steps(s.Else, env)
}

func (r *exactRun) met(condition Expr, at Place, env environment) (bool, error) {
	r.at = at
	v, err := r.value(condition, env)
	if err != nil {
		return false, err
	}
	met := v.number.Sign() != 0
	r.visited(visit{place: at, yes: met})
	return met, nil
}

func (r *exactRun) visited(v visit) {
	v.turn = min(r.turn, sidedTurns+1)
	r.visits[v] = true
}

func (r *exactRun) call(s Step, env environment) (ending, error) {
	turn := r.turn
	end, err := r.steps(s.Body, maps.Clone(env))
	r.turn = turn
	switch {
	case err != nil:
		return ending{}, err
	case end.kind == StepPanic:
		return end, nil
	case end.kind != StepReturn:
		return ending{}, unended(s.Body, noReturn)
	}
	for name := range env {
		env[name] = end.env[name]
	}
	return ending{}, env.assign(s.Targets, end.values)
}

func (r *exactRun) loop(s Step, env environment) (ending, error) {
	if s.Loop == nil {
		return ending{}, errors.New("a loop can't be followed here")
	}
	outer := r.turn
	defer func() { r.turn = outer }()
	entry := maps.Clone(env)
	for turn := 0; ; turn++ {
		r.turn = turn + 1
		at := r.reach(s.Loop.Number, turn+1, env, entry)
		if end, err := r.steps(s.Loop.Test, env); err != nil || end.kind != "" {
			return end, err
		}
		met, err := r.met(s.Condition, s.Place, env)
		if err != nil || !met {
			return ending{}, err
		}
		if at < len(r.heads) {
			r.heads[at].ran = true
		}
		r.longest = max(r.longest, turn+1)
		r.repeated[s.Loop.Number] = max(r.repeated[s.Loop.Number], turn+1)
		if s.Loop.Called == "" && len(r.turns) < mostTurns {
			seen, err := r.seen(env, s.Loop.Variables, s.Loop.Lists)
			if err != nil {
				return ending{}, err
			}
			r.turns = append(r.turns, Turn{Loop: s.Loop.Number, Seen: seen})
		}
		end, err := r.steps(s.Body, env)
		switch {
		case err != nil || end.kind == StepPanic || end.kind == StepReturn:
			return end, err
		case end.kind == StepBreak:
			return ending{}, nil
		}
		if end, err := r.steps(s.Loop.After, env); err != nil || end.kind != "" {
			return end, err
		}
	}
}

func (r *exactRun) reach(loop, turn int, env, entry environment) int {
	now, at := env.since(entry), len(r.heads)
	if len(r.heads) < mostHeads {
		r.heads = append(r.heads, head{loop, turn, false, now, maps.Clone(r.latest), len(r.picks), r.top})
	}
	r.latest[loop] = now
	return at
}

func (r *exactRun) values(list []Expr, env environment) ([]exactValue, error) {
	out := make([]exactValue, len(list))
	for i, e := range list {
		v, err := r.value(e, env)
		if err != nil {
			return nil, err
		}
		out[i] = v
	}
	return out, nil
}

func (r *exactRun) value(e Expr, env environment) (exactValue, error) {
	if r.left--; r.left < 0 {
		return exactValue{}, errTooLong
	}
	switch e.Op {
	case OpConst:
		return exactValue{number: e.Number}, nil
	case OpVar:
		v, ok := env[e.Name]
		if !ok {
			v, ok = r.known[e.Name]
		}
		if d, later := r.defined[e.Name]; !ok && later {
			var err error
			if v, err = r.value(d, env); err != nil {
				return exactValue{}, err
			}
			r.known[e.Name], ok = v, true
		}
		if !ok {
			return exactValue{}, flawed("the translated function reads %s before it has a value", e.Name)
		}
		return v, nil
	}
	if v, decided, err := r.lazily(e, env); decided || err != nil {
		return v, err
	}
	args, err := r.values(e.Args, env)
	if err != nil {
		return exactValue{}, err
	}
	switch e.Op {
	case OpItem:
		if args[0].memory.cells == nil || !args[1].number.IsInt64() {
			return exactValue{}, flawed("the translated function reads an item of something that has none")
		}
		at := args[1].number.Int64()
		if n := args[0].memory.item(at); n != nil {
			return exactValue{number: n}, nil
		}
		return exactValue{}, flawed("the translated function reads address %d, %w", at, errNothingThere)
	case OpPut, OpCopy, OpFill:
		m, err := r.changed(e.Op, args)
		return exactValue{memory: m}, err
	}
	if e.Op == OpCount {
		return r.count(args)
	}
	numbers := make([]*big.Int, len(args))
	for i, a := range args {
		if numbers[i] = a.number; a.number == nil {
			return exactValue{}, flawed("the translated function uses %s on a memory", e.Op)
		}
	}
	n, defined, err := meaning(e, numbers)
	if err == nil && !defined {
		err = undefined(e)
	}
	return exactValue{number: n}, err
}

func (r *exactRun) count(args []exactValue) (exactValue, error) {
	start, length := args[1].number, args[2].number
	if args[0].memory.cells == nil || !start.IsInt64() || !length.IsInt64() {
		return exactValue{}, flawed("the translated function counts items of something that has none")
	}
	n := int64(0)
	for i := range length.Int64() {
		if r.left--; r.left < 0 {
			return exactValue{}, errTooLong
		}
		item := args[0].memory.item(start.Int64() + i)
		if item == nil {
			return exactValue{}, flawed("the translated function counts address %d, %w", start.Int64()+i, errNothingThere)
		}
		if item.Cmp(args[3].number) == 0 {
			n++
		}
	}
	return exactValue{number: big.NewInt(n)}, nil
}

func (r *exactRun) lazily(e Expr, env environment) (v exactValue, decided bool, err error) {
	if e.Op == OpEvery {
		v, err = r.every(e, env)
		return v, true, err
	}
	isTruth := e.Type.IsBool() && (e.Op == OpAnd || e.Op == OpOr)
	if !isTruth && e.Op != OpChoose {
		return exactValue{}, false, nil
	}
	first, err := r.value(e.Args[0], env)
	if err != nil {
		return exactValue{}, false, err
	}
	met := first.number.Sign() != 0
	if e.Op == OpChoose && r.visits != nil {
		r.visited(visit{place: r.at, yes: met, of: &e.Args[0]})
	}
	switch {
	case isTruth && met == (e.Op == OpOr):
		return first, true, nil
	case isTruth || met:
		v, err = r.value(e.Args[1], env)
	default:
		v, err = r.value(e.Args[2], env)
	}
	return v, true, err
}

func (r *exactRun) every(e Expr, env environment) (exactValue, error) {
	if len(e.Args) != 4 {
		return r.everyValue(e, env)
	}
	ends, err := r.values(e.Args[1:3], env)
	if err != nil {
		return exactValue{}, err
	}
	inner := maps.Clone(env)
	for n := ends[0].number; n.Cmp(ends[1].number) < 0; n = plus(n, 1) {
		inner[e.Args[0].Name] = exactValue{number: n}
		held, err := r.value(e.Args[3], inner)
		if err != nil || held.number.Sign() == 0 {
			return held, err
		}
	}
	return exactValue{number: big.NewInt(1)}, nil
}

func (env environment) numbers() map[string]*big.Int {
	out := map[string]*big.Int{}
	for name, v := range env {
		if v.number != nil {
			out[name] = v.number
		}
	}
	return out
}

func (r *exactRun) everyValue(e Expr, env environment) (exactValue, error) {
	rule := e.Args[1]
	if rule.Op != OpEq || rule.Args[0].Op != OpCount || rule.Args[1].Op != OpCount {
		return exactValue{}, errors.New("the translated function asks for every value of a type")
	}
	inner := maps.Clone(env)
	for _, c := range rule.Args {
		args, err := r.values(c.Args[:3], env)
		if err != nil {
			return exactValue{}, err
		}
		if !args[2].number.IsInt64() {
			return exactValue{}, errTooLong
		}
		for i := range args[2].number.Int64() {
			at := plus(args[1].number, i)
			if inner[e.Args[0].Name], err = r.value(Apply(OpItem, c.Args[3].Type, c.Args[0], Const(address, at)), env); err != nil {
				return exactValue{}, err
			}
			held, err := r.value(rule, inner)
			if err != nil || held.number.Sign() == 0 {
				return held, err
			}
		}
	}
	return exactValue{number: big.NewInt(1)}, nil
}
