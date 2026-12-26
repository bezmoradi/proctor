package proof

import (
	"context"
	"errors"
	"fmt"
	"math/big"
	"slices"
)

const (
	searchLength = 3
	searchTurns  = 8
	mostShapes   = 64
	mostBound    = 8
	fewRun       = 2_000
	patience     = 20
)

const (
	loopRulesUnsupported = "rules at a loop aren't supported yet"
	noInputSeen          = "no input that meets requires was found by exact arithmetic, so PROVEN could rest on rules that contradict each other; make requires simpler, or check that some input meets it"
)

type study struct {
	input    Case
	run      followed
	ran      bool
	allowed  bool
	names    map[string]amount
	breaks   *doubt
	compared bool
}

func (q *inquiry) follow(ctx context.Context) (Verdict, error) {
	if err := q.checkRequires(ctx); err != nil {
		return Verdict{}, err
	}
	if err := q.supported(); err != nil {
		return Verdict{}, err
	}
	if err := q.studyAll(); err != nil {
		return Verdict{}, err
	}
	if early := q.simplestBroken(); early != nil {
		return q.breakEarly(ctx, early)
	}
	views, found, unsettled := q.complete(ctx)
	switch {
	case found != nil:
		return q.confirmFollowed(ctx, *found)
	case views != nil && unsettled == nil:
		return q.compareFollowed(ctx, views)
	}
	found, after, err := q.searchShort(ctx)
	switch {
	case err != nil:
		return Verdict{}, err
	case found != nil:
		return q.confirmFollowed(ctx, *found)
	case unsettled != nil:
		return Verdict{}, unsettled
	}
	return Verdict{}, q.needsRule(after)
}

func (q *inquiry) supported() error {
	if u := Unsupported(q.function.Steps); u != nil {
		return fmt.Errorf("%s: %s isn't supported yet", u.Place, u.What)
	}
	return nil
}

func (q *inquiry) checkRequires(ctx context.Context) error {
	for _, c := range chooseLists(q.function, slices.Concat(q.requires, q.ensures)) {
		if _, err := q.examine(c); err != nil {
			return err
		}
	}
	free, err := q.view(nil, following{each: -1, fixed: q.lengths(nil)}, 0)
	if err != nil {
		return err
	}
	for i := range q.requires {
		for k := range q.requires[i].accesses {
			if err := q.checkAccess(ctx, free, i, k); err != nil {
				return err
			}
		}
	}
	if slices.ContainsFunc(q.studies, func(s *study) bool { return s.allowed }) {
		return nil
	}
	a := free.find(ctx, free.allowed(goal{}), false)
	if !a.Found && a.Undecided == "" {
		return &Refusal{RuleNoInput, "no input meets requires, so any rule would hold; correct requires"}
	}
	c, found, err := q.anywhere(ctx, -1, func(v *view) (goal, bool) { return v.allowed(goal{}), true })
	switch {
	case err != nil:
		return err
	case !found && a.Undecided != "":
		return fmt.Errorf("whether an input meets requires: %s", a.Undecided)
	case !found:
		return nil
	}
	s, err := q.examine(c)
	if err == nil && !s.allowed {
		err = fmt.Errorf("Z3 found that %s meets requires, but by exact arithmetic it doesn't; %s", q.function.shown(c), ourMistake)
	}
	return err
}

func (q *inquiry) checkAccess(ctx context.Context, free *view, i, k int) error {
	a := &q.requires[i].accesses[k]
	want := func(v *view) (goal, bool) {
		g, err := v.outside(a, v.how.given(q.function))
		return goal{slices.Concat(v.requires[:i], g.conditions), g.bound}, err == nil
	}
	g, _ := want(free)
	answer := free.find(ctx, g, false)
	if !answer.Found && answer.Undecided == "" {
		return nil
	}
	c, found, err := q.anywhere(ctx, -1, want)
	if err != nil {
		return err
	}
	if found {
		if _, err := q.examine(c); err != nil {
			return err
		}
		return fmt.Errorf("Z3 found that %s in %s reads outside %s for %s, but by exact arithmetic it doesn't; %s", a.text, q.requires[i].text, a.list, q.function.shown(c), ourMistake)
	}
	if answer.Undecided != "" {
		return fmt.Errorf("whether %s in %s reads outside %s: %s", a.text, q.requires[i].text, a.list, answer.Undecided)
	}
	return fmt.Errorf("%s in %s reads outside %s, but only for lists too long to show; put a condition before it", a.text, q.requires[i].text, a.list)
}

func (q *inquiry) examine(c Case) (*study, error) {
	if err := q.function.holdsCase(c); err != nil {
		return nil, err
	}
	s := &study{input: c, names: q.function.givenAmounts(c), allowed: true}
	for _, r := range q.requires {
		held, err := holds(r, s.names)
		if err != nil && !errors.Is(err, errTooMuch) {
			return nil, r.misread(err, q.function.shown(c))
		}
		if s.allowed = err == nil && held; !s.allowed {
			break
		}
	}
	q.studies = append(q.studies, s)
	return s, nil
}

func (r rule) misread(err error, input string) error {
	outside, ok := errors.AsType[*outsideError](err)
	if !ok {
		return err
	}
	return r.refusal(fmt.Errorf("%w for %s; put a condition before it, such as len(%s) > 0 &&", outside, input, outside.list))
}

func (q *inquiry) studyAll() error {
	long := 0
	for _, s := range q.studies {
		most := mostRun
		if long >= patience {
			most = fewRun
		}
		err := q.study(s, most)
		if errors.Is(err, errTooLong) {
			long++
		} else if err != nil {
			return err
		}
	}
	return nil
}

func (q *inquiry) study(s *study, most int) error {
	run, err := q.function.follow(s.input, most)
	if err != nil {
		return err
	}
	s.run, s.ran = run, true
	if !s.allowed {
		return nil
	}
	if run.Panic != "" {
		s.breaks = &doubt{panics: run.Panic, breaks: panicAt(run.Panic, run.at)}
		return nil
	}
	names := q.function.allAmounts(s.input, run.Seen)
	for i := range q.ensures {
		r := &q.ensures[i]
		held, err := holds(*r, names)
		if errors.Is(err, errTooMuch) {
			continue
		}
		if err != nil {
			return r.misread(err, q.function.shown(s.input))
		}
		if !held {
			d := ruleDoubt(r, Expr{}, Truth(false))
			s.breaks = &d
			return nil
		}
	}
	return nil
}

func (q *inquiry) simplestBroken() *study {
	var out *study
	for _, s := range q.studies {
		if s.breaks != nil && (out == nil || q.shapeOf(s.input).total() < q.shapeOf(out.input).total()) {
			out = s
		}
	}
	return out
}

func (q *inquiry) wants(d doubt) func(*view) (goal, bool) {
	return func(v *view) (goal, bool) {
		i := slices.IndexFunc(v.doubts, d.same)
		if i < 0 {
			return goal{}, false
		}
		return v.doubtful(v.doubts[i]), true
	}
}

func (q *inquiry) breakEarly(ctx context.Context, early *study) (Verdict, error) {
	own := q.shapeOf(early.input)
	each := min(max(early.run.longest, 1), mostTurns)
	for level := range int64(searchLength + 1) {
		for _, s := range q.shapes(level) {
			if s.total() > own.total() {
				continue
			}
			c, found, err := q.example(ctx, s, each, q.wants(*early.breaks))
			if err != nil {
				return Verdict{}, err
			}
			if found {
				return q.confirmFollowed(ctx, c)
			}
		}
	}
	c, found, err := q.example(ctx, own, each, q.wants(*early.breaks))
	switch {
	case err != nil:
		return Verdict{}, err
	case !found:
		c = early.input
	}
	return q.confirmFollowed(ctx, c)
}

func (q *inquiry) longest(s shape) (turns int, ends bool) {
	for _, x := range q.studies {
		if !x.allowed || s != nil && !slices.Equal(s, q.shapeOf(x.input)) {
			continue
		}
		if !x.ran {
			return 0, false
		}
		turns = max(turns, x.run.longest)
	}
	return turns, turns <= mostTurns
}

func (q *inquiry) complete(ctx context.Context) ([]*view, *Case, error) {
	shapes := []shape{nil}
	if q.function.loops() {
		if bounded := q.bounded(ctx); bounded != nil {
			shapes = bounded
		}
	}
	views, found, err := q.completeAll(ctx, shapes)
	if err != nil && !q.function.loops() {
		if bounded := q.bounded(ctx); bounded != nil {
			return q.completeAll(ctx, bounded)
		}
	}
	return views, found, err
}

func (q *inquiry) completeAll(ctx context.Context, shapes []shape) ([]*view, *Case, error) {
	var views []*view
	for _, s := range shapes {
		v, err := q.closed(ctx, s)
		if v == nil || err != nil {
			return nil, nil, err
		}
		d, err := v.settleAll(ctx)
		if err != nil {
			return nil, nil, err
		}
		if d != nil {
			c, err := q.show(ctx, v, *d)
			return nil, c, err
		}
		views = append(views, v)
	}
	return views, nil, nil
}

func (q *inquiry) show(ctx context.Context, v *view, d doubt) (*Case, error) {
	find := func() (Case, bool, error) { return q.anywhere(ctx, v.how.each, q.wants(d)) }
	if v.shape != nil {
		find = func() (Case, bool, error) { return q.example(ctx, v.shape, v.how.each, q.wants(d)) }
	}
	c, found, err := find()
	switch {
	case err != nil:
		return nil, err
	case !found:
		return nil, fmt.Errorf("%s: Z3 found that an input does this, but none that Proctor can show and run; let requires allow fewer inputs", d.asks)
	}
	return &c, nil
}

func (q *inquiry) closed(ctx context.Context, s shape) (*view, error) {
	each, ends := q.longest(s)
	for ends {
		v, err := q.view(s, following{each: each, fixed: q.lengths(s)}, 0)
		if err != nil {
			return nil, err
		}
		if len(v.open) == 0 {
			return v, nil
		}
		a := v.find(ctx, v.allowed(goal{conditions: []Expr{v.opened()}}), true)
		if !a.Found && a.Undecided == "" {
			return v, nil
		}
		if a.Undecided != "" || each >= mostTurns {
			break
		}
		each = min(max(2*each, 1), mostTurns)
	}
	return nil, nil
}

func (q *inquiry) bounded(ctx context.Context) []shape {
	slots := q.function.slots()
	if len(slots) == 0 {
		return nil
	}
	most := make(shape, len(slots))
	for _, s := range q.studies {
		if s.allowed {
			for i, n := range q.shapeOf(s.input) {
				most[i] = max(most[i], n)
			}
		}
	}
	free, err := q.view(nil, following{each: -1, fixed: q.lengths(nil)}, 0)
	if err != nil {
		return nil
	}
	plain := *free
	plain.requires = slices.DeleteFunc(slices.Clone(free.requires), overAll)
	for i := range slots {
		n, ok := plain.longestList(ctx, i, most[i])
		if !ok && len(plain.requires) < len(free.requires) {
			n, ok = free.longestList(ctx, i, most[i])
		}
		if !ok {
			return nil
		}
		most[i] = n
	}
	return shapesUpTo(most)
}

func (v *view) longestList(ctx context.Context, slot int, most int64) (int64, bool) {
	length := number64(v.q.function.slots()[slot].Length)
	for most <= mostBound {
		a := v.find(ctx, v.allowed(goal{conditions: []Expr{Apply(OpLt, Bool, numberOf(most), length)}}), true)
		if a.Undecided != "" {
			return 0, false
		}
		if !a.Found {
			return most, true
		}
		most = max(v.q.shapeOf(a.Case)[slot], most+1)
	}
	return 0, false
}

func overAll(e Expr) bool {
	return e.Op == OpEvery || e.Op == OpCount || slices.ContainsFunc(e.Args, overAll)
}

type searched struct {
	turns   int
	length  int64
	settled bool
}

func (q *inquiry) searchShort(ctx context.Context) (*Case, searched, error) {
	out := searched{turns: mostTurns}
	for level := range int64(searchLength + 1) {
		shapes := q.shapes(level)
		if len(shapes) == 0 {
			break
		}
		turns := out.turns
		for _, s := range shapes {
			v, err := q.view(s, following{each: searchTurns, fixed: q.lengths(s)}, 0)
			if err != nil {
				return nil, out, err
			}
			d, err := v.settleAll(ctx)
			if d != nil {
				var c *Case
				if c, err = q.show(ctx, v, *d); c != nil {
					return c, out, nil
				}
			}
			if err != nil {
				return nil, out, nil
			}
			for _, o := range v.open {
				turns = min(turns, o.turns)
			}
		}
		if turns == 0 {
			break
		}
		out = searched{turns, level, true}
	}
	return nil, out, nil
}

func (q *inquiry) needsRule(after searched) error {
	v, err := q.view(nil, following{each: 1, fixed: q.lengths(nil)}, 0)
	if err != nil {
		return err
	}
	if len(v.open) == 0 {
		return errors.New("Proctor followed every loop to its end, but didn't settle the rules; " + ourMistake)
	}
	loop := v.open[0]
	told := fmt.Sprintf("%s: the loop %q may take more turns than Proctor follows, and %s", loop.place, loop.line, loopRulesUnsupported)
	if after.settled {
		within := ""
		if len(q.function.slots()) > 0 {
			within = fmt.Sprintf(", with at most %d items in each list,", after.length)
		}
		told += fmt.Sprintf("; no input that ends within %d turns%s breaks a rule or panics, which doesn't prove it for the others", after.turns, within)
	}
	return errors.New(told)
}

func (q *inquiry) confirmFollowed(ctx context.Context, c Case) (Verdict, error) {
	s, err := q.examine(c)
	if err != nil {
		return Verdict{}, err
	}
	if err := q.study(s, mostRun); err != nil {
		return Verdict{}, err
	}
	outcomes, err := q.run(ctx, []Case{c})
	if err != nil {
		return Verdict{}, err
	}
	if err := q.sameAs(s, outcomes[0]); err != nil {
		return Verdict{}, err
	}
	if s.breaks == nil {
		return Verdict{}, fmt.Errorf("Z3 found that %s breaks a rule, but by exact arithmetic it doesn't; %s", q.function.shown(c), ourMistake)
	}
	v := Verdict{Result: Broken, Breaks: s.breaks.breaks, Input: q.function.shownGiven(c)}
	if s.breaks.rule != nil {
		v.Gives = q.function.toldResults(c, outcomes[0])
	}
	return v, nil
}

func (q *inquiry) sameAs(s *study, real Outcome) error {
	f := q.function
	if err := f.fits(s.input, real); err != nil {
		return err
	}
	wrong := func(where, own, theirs string) error {
		return fmt.Errorf("Proctor's own steps and the compiled function disagree%s: for %s Proctor gets %s, and the function gives %s; %s", where, f.shown(s.input), own, theirs, ourMistake)
	}
	own := s.run.Outcome
	if own.Panic != real.Panic || own.Panic == "" && !own.Seen.equals(real.Seen, f.Results, f.Returned, s.input.cells()) {
		return wrong("", f.toldResults(s.input, own), f.toldResults(s.input, real))
	}
	if len(own.Turns) != len(real.Turns) {
		return wrong(" on the turns of its loops", fmt.Sprint(len(own.Turns)), fmt.Sprint(len(real.Turns)))
	}
	loops := map[int]*Loop{}
	anyStep(f.Steps, func(s Step) bool {
		if s.Kind == StepLoop && s.Loop.Called == "" {
			loops[s.Loop.Number] = s.Loop
		}
		return false
	})
	for i, t := range own.Turns {
		r, l := real.Turns[i], loops[t.Loop]
		if r.Loop != t.Loop || !t.equals(r.Seen, l.Variables, l.Lists, s.input.cells()) {
			return wrong(fmt.Sprintf(" at turn %d of all turns, in the loop %q", i+1, l.Line), l.told(t.Seen), l.told(r.Seen))
		}
	}
	return nil
}

func (s Seen) equals(other Seen, vars []Variable, lists []List, size int64) bool {
	if len(other.Values) != len(vars) || len(s.Values) != len(vars) || slices.Contains(other.Values, nil) {
		return false
	}
	loose := map[string]bool{}
	for _, l := range lists {
		at := func(part string) int {
			return slices.IndexFunc(vars, func(v Variable) bool { return v.Name == part })
		}
		start, room := at(l.Start), at(l.Capacity)
		switch {
		case start < 0:
		case l.isText():
			loose[l.Start] = true
		case s.Values[room].Sign() == 0:
			loose[l.Start] = true
		case s.Values[start].Cmp(big.NewInt(size)) >= 0 && other.Values[start].Sign() < 0:
			loose[l.Start], loose[l.Capacity] = true, true
		}
	}
	for i, v := range vars {
		if !loose[v.Name] && s.Values[i].Cmp(other.Values[i]) != 0 {
			return false
		}
	}
	same := func(a, b Memory) bool {
		return slices.EqualFunc(a, b, func(m, n *big.Int) bool { return n != nil && m.Cmp(n) == 0 })
	}
	return slices.EqualFunc(s.Items, other.Items, same) && slices.EqualFunc(s.Memories, other.Memories, same)
}
