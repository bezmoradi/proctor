package proof

import (
	"context"
	"maps"
	"math/big"
	"slices"
)

const (
	mostCells = 64
	smallMost = 9

	textItemRoom = 3
	mostPaths    = 64
	mostForks    = 16
)

type shape []int64

type view struct {
	q     *inquiry
	how   following
	shape shape
	cells int64
	paths
	facts    []Expr
	requires []Expr
	doubts   []doubt

	complete, divided bool
	alone             []*view
}

type goal struct {
	conditions []Expr
	bound      []Variable
}

func (s shape) total() (n int64) {
	for _, l := range s {
		n += l
	}
	return n
}

func (s shape) roomy() int64 { return 2*s.total() + 8 }

func (q *inquiry) textRoom() int64 {
	items := q.function.textItems()
	if len(items) == 0 {
		return 0
	}
	room := int64(len(items) * textItemRoom)
	for _, r := range slices.Concat(q.requires, q.ensures) {
		anyTerm(r.term, func(t Term) bool {
			if t.Op == "text" {
				room += int64(len(t.Args))
			}
			return false
		})
	}
	return room
}

func (q *inquiry) lengths(s shape) map[string]Expr {
	out := map[string]Expr{}
	for i, l := range q.function.slots() {
		if s != nil {
			out[l.Length] = numberOf(s[i])
		}
		if q.function.alone(l) {
			out[l.Start] = numberOf(0)
		}
	}
	return out
}

func (q *inquiry) ground(s shape) (fixed map[string]Expr, cells int64) {
	fixed = q.lengths(s)
	for i, l := range q.function.slots() {
		fixed[l.Start] = numberOf(cells)
		if s[i] == 0 || q.function.alone(l) {
			fixed[l.Start] = numberOf(0)
		}
		if !l.isText() {
			fixed[l.Capacity] = numberOf(s[i])
		}
		cells += s[i]
	}
	cells = max(cells, 1) + q.textRoom()
	if q.function.Free.Name != "" {
		fixed[q.function.Free.Name] = numberOf(cells)
	}
	return fixed, cells
}

func (q *inquiry) view(s shape, how following, cells int64) (*view, error) {
	v := &view{q: q, how: how, shape: s, cells: cells}
	v.how.fold, v.how.stopped = true, q.stopped
	var err error
	if how.each >= 0 {
		if v.paths, err = walk(q.function, v.how); err != nil {
			return nil, err
		}
	}
	v.stores.stopped = q.stopped
	given := v.how.given(q.function)
	facts := append(q.function.facts(), q.function.textFacts(cells)...)
	if cells > 0 && q.function.Free.Name != "" {
		facts = append(facts, Apply(OpLe, Bool, Read(q.function.Free), numberOf(cells)))
	}
	if v.facts, err = v.all(facts, given); err != nil {
		return nil, err
	}
	if v.requires, err = v.all(conditions(q.requires), given); err != nil {
		return nil, err
	}
	if how.each >= 0 && how.plans == nil {
		err = v.raiseDoubts(given)
	}
	return v, err
}

func (v *view) expr(e Expr, values map[string]Expr) (Expr, error) {
	r, err := resolve(e, values)
	if err != nil {
		return Expr{}, err
	}
	return simplify(r, v.stores), v.q.stopped()
}

func (v *view) all(list []Expr, values map[string]Expr) ([]Expr, error) {
	out := make([]Expr, len(list))
	for i, e := range list {
		var err error
		if out[i], err = v.expr(e, values); err != nil {
			return nil, err
		}
	}
	return out, nil
}

func (v *view) raiseDoubts(given map[string]Expr) error {
	v.doubts = merged(v.panics, panicPoint.doubt)
	if isZero(v.returned) {
		return nil
	}
	values := maps.Clone(given)
	for i, r := range v.q.function.Results {
		values[r.Name] = v.results[i]
	}
	for name, e := range v.ends {
		values[atTheEnd+name] = e
	}
	for i := range v.q.ensures {
		r := &v.q.ensures[i]
		for k := range r.accesses {
			g, err := v.outside(&r.accesses[k], values)
			if err != nil {
				return err
			}
			v.doubts = append(v.doubts, doubt{asks: "whether " + r.accesses[k].text + " in " + r.text + " reads outside " + r.accesses[k].list, reached: v.returned, rule: r, access: &r.accesses[k], broken: g.conditions[0], bound: g.bound})
		}
		held, err := v.expr(r.expr, values)
		if err != nil {
			return err
		}
		v.doubts = append(v.doubts, ruleDoubt(r, v.returned, held))
	}
	return nil
}

func (v *view) outside(a *access, values map[string]Expr) (goal, error) {
	inner, free := maps.Clone(values), slices.Clone(a.bound)
	for i, b := range a.bound {
		free[i].Name = "one " + b.Name
		inner[b.Name] = Read(free[i])
	}
	broken := a.outside
	for _, g := range slices.Backward(a.guards) {
		broken = Both(g, broken)
	}
	e, err := v.expr(broken, inner)
	return goal{[]Expr{e}, free}, err
}

func (d doubt) same(other doubt) bool {
	return d.panics == other.panics && d.breaks == other.breaks && d.rule == other.rule && d.access == other.access
}

func (v *view) find(ctx context.Context, g goal, quick bool) Answer {
	if err := v.q.stopped(); err != nil {
		return Answer{Undecided: err.Error()}
	}
	question, possible, err := v.question(g)
	switch {
	case err != nil:
		return Answer{Undecided: err.Error()}
	case !possible:
		return Answer{}
	}
	question.Wanted, question.Quick = v.q.function.Params, quick
	question.Whole = v.writes() != v.q.turned
	a := v.q.meter.Find(ctx, question)
	if a.Undecided != "" && len(question.Memories) > 0 && ctx.Err() == nil {
		question.Whole = !question.Whole
		if other := v.q.meter.Find(ctx, question); other.Undecided == "" {
			a, v.q.turned = other, !v.q.turned
		}
	}
	if a.Found {
		a.Case = v.whole(a.Case)
	}
	return a
}

func (v *view) writes() bool {
	for _, e := range v.stores.memories {
		if !e.isTextConstant() {
			return true
		}
	}
	return false
}

func (v *view) question(g goal) (q Question, possible bool, err error) {
	q = Question{Inputs: slices.Concat(v.q.function.inputs(), g.bound), Memories: slices.Clone(v.q.function.Memories), Cells: int(v.cells)}
	for _, u := range v.unknown {
		if u.Type.Memory {
			q.Memories = append(q.Memories, u)
		} else {
			q.Inputs = append(q.Inputs, u)
		}
	}
	for _, c := range slices.Concat(v.facts, g.conditions) {
		if isTrue(c) {
			continue
		}
		if isZero(c) {
			return Question{}, false, nil
		}
		c = oneValue(c, false, &q)
		q.Conditions = append(q.Conditions, c)
	}
	counted, err := v.counted(q.Conditions)
	q.Conditions = append(q.Conditions, counted...)
	q.Definitions = needed(v.definitions, q.Conditions)
	return q, true, err
}

func needed(all []Definition, conditions []Expr) []Definition {
	reads := map[string]bool{}
	var read func(Expr)
	read = func(e Expr) {
		if e.Op == OpVar {
			reads[e.Name] = true
		}
		for _, a := range e.Args {
			read(a)
		}
	}
	for _, c := range conditions {
		read(c)
	}
	var out []Definition
	for _, d := range slices.Backward(all) {
		if reads[d.Variable.Name] {
			read(d.Value)
			out = append(out, d)
		}
	}
	slices.Reverse(out)
	return out
}

func (v *view) whole(c Case) Case {
	c.Values = slices.Clone(c.Values)
	for i, p := range v.q.function.Params {
		if fixed, ok := v.how.fixed[p.Name]; ok {
			c.Values[i] = fixed.Number
		}
	}
	if len(c.Memories) == 0 {
		c.Memories = blank(v.q.function, max(v.cells, 1))
	}
	return c
}

func (v *view) allowed(g goal) goal {
	return goal{slices.Concat(v.requires, g.conditions), g.bound}
}

func (v *view) doubtful(d doubt) goal {
	g := goal{[]Expr{d.reached}, d.bound}
	if d.rule != nil {
		g.conditions = append(g.conditions, d.broken)
	}
	return v.allowed(g)
}

func (v *view) settle(ctx context.Context, d doubt) Answer {
	v.q.doing = "finding out " + d.asks
	a := v.find(ctx, v.doubtful(d), true)
	if a.Undecided == "" {
		return a
	}
	if v.complete {
		if each := v.eachPath(ctx, d); each.Found || each.none() {
			return each
		}
	}
	parts := v.split(d)
	if len(parts) == 1 {
		return v.find(ctx, v.doubtful(d), false)
	}
	undecided := Answer{}
	for _, p := range parts {
		a := v.settle(ctx, p)
		if a.Found {
			return a
		}
		if a.Undecided != "" {
			undecided = a
		}
	}
	return undecided
}

func (v *view) eachPath(ctx context.Context, d doubt) Answer {
	if v.alone == nil {
		v.alone = append([]*view{}, v.onePathEach(nil)...)
	}
	if len(v.alone) < 2 {
		return Answer{Undecided: "it has too few or too many paths to ask about each"}
	}
	for _, p := range v.alone {
		if g, reached := v.q.wants(d)(p); reached {
			if a := p.find(ctx, g, true); !a.none() {
				return a
			}
		}
	}
	v.divided = true
	return Answer{}
}

func (v *view) onePathEach(taken []bool) []*view {
	how := v.how
	how.taken = taken
	p, err := v.q.view(v.shape, how, v.cells)
	if err != nil {
		return nil
	}
	if p.forks <= len(taken) {
		return []*view{p}
	}
	if len(taken) == mostForks {
		return nil
	}
	var out []*view
	for _, way := range []bool{true, false} {
		more := v.onePathEach(append(slices.Clip(taken), way))
		if out = append(out, more...); len(more) == 0 || len(out) > mostPaths {
			return nil
		}
	}
	return out
}

func (v *view) split(d doubt) []doubt {
	var out []doubt
	if d.rule != nil {
		for _, broken := range alternatives(d.broken) {
			part := d
			part.broken = broken
			out = append(out, part)
		}
		if len(out) > 1 {
			return out
		}
	}
	if !d.split && d.rule != nil && len(v.ways) > 1 {
		out = nil
		for _, w := range v.ways {
			part := d
			part.reached, part.split = w, true
			out = append(out, part)
		}
		return out
	}
	return []doubt{d}
}

func alternatives(e Expr) []Expr {
	switch {
	case e.Op == OpOr && e.Type.IsBool():
		return append(alternatives(e.Args[0]), alternatives(e.Args[1])...)
	case e.Op == OpNot && e.Args[0].Op == OpAnd && e.Type.IsBool():
		return append(alternatives(Not(e.Args[0].Args[0])), alternatives(Not(e.Args[0].Args[1]))...)
	case e.Op == OpNot && e.Args[0].Op == OpNot && e.Type.IsBool():
		return alternatives(e.Args[0].Args[0])
	}
	return []Expr{e}
}

func (v *view) settleAll(ctx context.Context, unshown []doubt) (broken *doubt, met []doubt, undecided error) {
	for _, d := range v.gapDoubts() {
		if slices.ContainsFunc(unshown, d.same) {
			continue
		}
		if a := v.settle(ctx, d); a.Found {
			return &d, nil, nil
		} else if a.Undecided != "" {
			return nil, nil, d.undecided(a)
		}
	}
	calm := v.calm(ctx)
	for _, d := range v.doubts {
		if d.rule == nil && calm || slices.ContainsFunc(unshown, d.same) {
			continue
		}
		a := v.settle(ctx, d)
		if a.Found {
			return &d, nil, nil
		}
		if a.Undecided != "" && undecided == nil {
			undecided = d.undecided(a)
		}
		if a.metValues() {
			met = append(met, d)
		}
	}
	return nil, met, undecided
}

func (v *view) calm(ctx context.Context) bool {
	if v.q.pastPanics {
		return true
	}
	panics := Truth(false)
	for _, d := range v.doubts {
		if d.rule == nil {
			panics = shorterTruth(Either(panics, d.reached), panics, d.reached)
		}
	}
	a := v.find(ctx, v.allowed(goal{conditions: []Expr{panics}}), true)
	return !a.Found && a.Undecided == ""
}

func (v *view) opened() Expr {
	out := Truth(false)
	for _, o := range v.open {
		out = shorterTruth(Either(out, o), out, o)
	}
	return out
}

func (q *inquiry) small(cells, least int64) []Expr { return q.within(cells, least, smallMost) }

func (q *inquiry) within(cells, least, most int64) []Expr {
	f := q.function
	var out []Expr
	within := func(e Expr, lo, hi int64) {
		if !e.Type.IsBool() {
			if !e.Type.Signed {
				lo = max(lo, 0)
			}
			out = append(out, Apply(OpLe, Bool, Const(e.Type, big.NewInt(lo)), e), Apply(OpLe, Bool, e, Const(e.Type, big.NewInt(hi))))
		}
	}
	for _, p := range f.Params {
		if !slices.ContainsFunc(f.Given, func(l List) bool { return l.has(p.Name) }) {
			within(Read(p), least, most)
		}
	}
	texts := f.textItems()
	for _, m := range f.Memories {
		if slices.ContainsFunc(texts, func(i Item) bool { return i.Memory == m.Name || i.Length == m.Name }) {
			continue
		}
		isText := slices.ContainsFunc(texts, func(i Item) bool { return i.Text == m.Name }) ||
			slices.ContainsFunc(f.Given, func(l List) bool { return l.isText() && l.Items[0].Memory == m.Name })
		for i := range cells {
			item := Apply(OpItem, m.Type.item(), Read(m), numberOf(i))
			if isText {
				within(item, 'a', 'z')
			} else {
				within(item, least, most)
			}
		}
	}
	return out
}

func (q *inquiry) example(ctx context.Context, s shape, each int, want func(*view) (goal, bool)) (Case, bool, error) {
	fixed, cells := q.ground(s)
	set := maps.Clone(fixed)
	for _, l := range q.function.slots() {
		if !l.isText() {
			set[l.Set] = Truth(true)
		}
	}
	try := func(fixed map[string]Expr, cells int64, more []Expr, quick bool) (Case, bool, error) {
		v, err := q.view(s, following{each: each, fixed: fixed}, cells)
		if err != nil {
			return Case{}, false, err
		}
		g, ok := want(v)
		if !ok {
			return Case{}, false, nil
		}
		g.conditions = slices.Concat(g.conditions, more)
		a := v.find(ctx, g, quick)
		return a.Case, a.Found, nil
	}
	loose, found, err := try(q.lengths(s), s.roomy()+q.textRoom(), nil, false)
	if err != nil || !found {
		return Case{}, false, err
	}
	full := q.lengths(s)
	for i, l := range q.function.slots() {
		if !l.isText() {
			full[l.Capacity] = numberOf(s[i])
		}
	}
	small, near := q.small(cells, 0), q.small(cells, -smallMost)
	for _, t := range []struct {
		fixed map[string]Expr
		cells int64
		more  []Expr
	}{{set, cells, small}, {fixed, cells, small}, {set, cells, near}, {set, cells, nil}, {fixed, cells, nil}, {full, cells, small}, {full, cells, nil}, {q.lengths(s), cells + 1, nil}} {
		if c, found, err := try(t.fixed, t.cells, t.more, true); err != nil || found {
			return c, found, err
		}
	}
	return loose, true, nil
}

func (q *inquiry) anywhere(ctx context.Context, each int, want func(*view) (goal, bool)) (Case, bool, error) {
	for level := range int64(searchLength + 1) {
		for _, s := range q.shapes(level) {
			if c, found, err := q.example(ctx, s, each, want); err != nil || found {
				return c, found, err
			}
		}
	}
	slots := q.function.slots()
	if len(slots) == 0 {
		return Case{}, false, nil
	}
	v, err := q.view(nil, following{each: each, fixed: q.lengths(nil)}, mostCells)
	if err != nil {
		return Case{}, false, err
	}
	g, ok := want(v)
	if !ok {
		return Case{}, false, nil
	}
	a := v.find(ctx, g, false)
	if !a.Found {
		return Case{}, false, nil
	}
	return q.example(ctx, q.shapeOf(a.Case), each, want)
}

func (q *inquiry) shapeOf(c Case) shape {
	numbers := q.function.numbers(c)
	out := shape{}
	for _, l := range q.function.slots() {
		out = append(out, numbers[l.Length].Int64())
	}
	return out
}

func (q *inquiry) shapes(level int64) []shape {
	most := make(shape, len(q.function.slots()))
	for i := range most {
		most[i] = level
	}
	return slices.DeleteFunc(shapesUpTo(most), func(s shape) bool {
		return level > 0 && (len(s) == 0 || slices.Max(s) != level)
	})
}

func shapesUpTo(most shape) []shape {
	count := int64(1)
	for _, n := range most {
		if count *= n + 1; count > mostShapes {
			return nil
		}
	}
	out := []shape{{}}
	for _, n := range most {
		var longer []shape
		for _, s := range out {
			for l := range n + 1 {
				longer = append(longer, append(slices.Clip(s), l))
			}
		}
		out = longer
	}
	slices.SortStableFunc(out, func(a, b shape) int { return int(a.total() - b.total()) })
	return out
}
