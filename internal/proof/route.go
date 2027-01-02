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

const noInputSeen = "no input that meets requires was found by exact arithmetic, so PROVEN could rest on rules that contradict each other; make requires simpler, or check that some input meets it"

const mostKept = 16_000_000

var errTooWide = errors.New("its loops go over so many values that comparing every turn with the compiled function takes more memory than Proctor gives one proof; use a shorter array, or let requires limit the turns")

type study struct {
	input    Case
	run      followed
	ran      bool
	allowed  bool
	names    map[string]amount
	after    map[string]amount
	others   []*study
	breaks   *doubt
	compared bool
}

func (q *inquiry) follow(ctx context.Context) (Verdict, error) {
	q.doing = "looking for inputs that meet requires"
	if err := q.checkRequires(ctx); err != nil {
		return Verdict{}, err
	}
	if err := q.supported(); err != nil {
		return Verdict{}, err
	}
	q.doing = "following the first inputs through the function"
	if err := q.studyAll(); err != nil {
		return Verdict{}, err
	}
	if early := q.simplestBroken(); early != nil {
		return q.breakEarly(ctx, early)
	}
	if err := q.seenFalse(); err != nil {
		return Verdict{}, err
	}
	q.doing = "following the function turn by turn"
	views, found, unsettled := q.complete(ctx)
	switch {
	case found != nil:
		return q.confirmFollowed(ctx, *found)
	case views != nil && unsettled == nil:
		q.views = views
		return q.compareFollowed(ctx, views)
	case unsettled != nil && !q.function.loops():
		short, err := q.searchShort(ctx)
		if err != nil {
			return Verdict{}, err
		}
		if short != nil {
			return q.confirmFollowed(ctx, *short)
		}
		return Verdict{}, unsettled
	}
	proven, failed, err := q.byRules(ctx)
	switch {
	case err != nil:
		return Verdict{}, err
	case failed == nil:
		q.ruled, q.byRule = true, proven
		return q.compareByRules(ctx, proven)
	case failed.input != nil:
		return q.confirmFollowed(ctx, *failed.input)
	}
	found, err = q.searchShort(ctx)
	switch {
	case err != nil:
		return Verdict{}, err
	case found != nil:
		return q.confirmFollowed(ctx, *found)
	}
	if unsettled != nil && failed.ruleless {
		return Verdict{}, fmt.Errorf("every turn of its loops was followed, but not settled: %w", unsettled)
	}
	return Verdict{}, failed.why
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
	free, err := q.freely()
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
		return fmt.Errorf("Z3 found that %s in %s %s for %s, but by exact arithmetic it doesn't; %s", a.text, q.requires[i].text, a.wrong.is(), q.function.shown(c), ourMistake)
	}
	if answer.Undecided != "" {
		return fmt.Errorf("whether %s in %s %s: %s", a.text, q.requires[i].text, a.wrong.is(), answer.Undecided)
	}
	return fmt.Errorf("%s in %s %s, but only for an input Proctor can't show; put a condition before it", a.text, q.requires[i].text, a.wrong.is())
}

func (q *inquiry) examine(c Case) (*study, error) {
	if err := q.stopped(); err != nil {
		return nil, err
	}
	if err := q.function.holdsCase(c); err != nil {
		return nil, err
	}
	names, err := q.function.givenAmounts(c)
	if err != nil {
		return nil, err
	}
	s := &study{input: c, names: names, allowed: true}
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
	misused, ok := errors.AsType[*misuseError](err)
	if !ok {
		return err
	}
	return r.refusal(fmt.Errorf("%w for %s; put a condition before it, such as %s", misused, input, misused.wrong.guard()))
}

func (q *inquiry) studyAll() error {
	long := 0
	var cut []*study
	for _, s := range q.studies {
		most := mostRun
		if long >= patience {
			most = fewRun
		}
		err := q.study(s, most)
		if errors.Is(err, errTooLong) {
			long++
			if most == fewRun && s.allowed {
				cut = append(cut, s)
			}
		} else if err != nil {
			return err
		}
	}
	if _, met := q.mostTop(); met {
		return nil
	}
	for _, s := range cut {
		if err := q.study(s, mostRun); !errors.Is(err, errTooLong) {
			return err
		}
	}
	return nil
}

func (q *inquiry) study(s *study, most int) error {
	run, err := q.function.follow(q.stopped, s.input, most, leastPick)
	if errors.Is(err, errTooLong) {
		return err
	}
	if err != nil {
		return q.forInput(s.input, err)
	}
	if s.ran, s.others = true, nil; run.open() {
		if s.others, err = q.picked(s, fewPickers()); err != nil {
			return err
		}
	}
	return q.take(s, run)
}

func (q *inquiry) picked(s *study, pickers []picker) ([]*study, error) {
	var out []*study
	for _, p := range pickers {
		run, err := q.function.follow(q.stopped, s.input, mostRun, p)
		if errors.Is(err, errTooLong) || err == nil && slices.ContainsFunc(out, func(o *study) bool { return o.run.samePicks(run) }) {
			continue
		}
		if err != nil {
			return nil, err
		}
		other := &study{input: s.input, names: s.names, allowed: s.allowed, ran: true}
		if err := q.take(other, run); err != nil {
			return nil, err
		}
		out = append(out, other)
	}
	return out, nil
}

func (q *inquiry) take(s *study, run followed) error {
	s.run, s.after = run, nil
	for _, t := range run.Turns {
		q.kept += len(t.Values)
		for _, m := range slices.Concat(t.Items, t.Memories) {
			q.kept += len(m)
		}
	}
	if q.kept > mostKept {
		return errTooWide
	}
	var err error
	if run.Panic == "" {
		if s.after, err = q.function.allAmounts(s.input, run.Seen); err != nil {
			return err
		}
	}
	s.breaks, err = q.broken(s)
	return err
}

func (q *inquiry) broken(s *study) (*doubt, error) {
	if !s.allowed || s.run.Panic != "" && q.pastPanics && !isOverflow(s.run.Panic) {
		return nil, nil
	}
	if s.run.Panic != "" {
		return &doubt{panics: s.run.Panic, breaks: panicAt(s.run.Panic, s.run.or, s.run.at)}, nil
	}
	for i := range q.ensures {
		r := &q.ensures[i]
		held, err := holds(*r, s.after)
		if errors.Is(err, errTooMuch) {
			continue
		}
		if err != nil {
			return nil, r.misread(err, q.function.shown(s.input))
		}
		if !held {
			d := ruleDoubt(r, Expr{}, Truth(false))
			return &d, nil
		}
	}
	return nil, nil
}

func (q *inquiry) matchRun(s *study, real Outcome, every bool) error {
	if err := q.function.fits(s.input, real); err != nil {
		return err
	}
	if !s.run.open() {
		if err := q.sameAs(s, s.run, real); err != nil {
			return err
		}
		return q.function.sameWatched(s.input, s.run.Outcome, real)
	}
	seen, err := q.asReal(s, real)
	if err != nil {
		return err
	}
	fits := func(all []*study) []*study {
		return slices.DeleteFunc(slices.Clone(all), func(o *study) bool { return q.sameAs(s, o.run, real) != nil })
	}
	met := fits(append(s.others, &study{run: s.run, after: s.after, breaks: s.breaks, input: s.input, names: s.names, allowed: s.allowed, ran: true}))
	if every || len(met) == 0 && seen == nil {
		all, err := q.picked(s, pickers(real.Values))
		if err != nil {
			return err
		}
		met = fits(all)
	}
	if seen != nil && !slices.ContainsFunc(met, func(o *study) bool { return o.run.samePicks(seen.run) }) {
		met = append(met, seen)
	}
	if len(met) == 0 {
		return q.function.unmatched(q.function.shown(s.input), q.function.toldResults(s.input, real))
	}
	s.run, s.after, s.breaks, s.others = met[0].run, met[0].after, met[0].breaks, met[1:]
	for _, o := range s.others {
		if o.broken() != s.broken() {
			return q.unpromised(s)
		}
	}
	if !every {
		return nil
	}
	if certain, err := q.certain(s, real); err != nil || certain {
		return err
	}
	return q.unpromised(s)
}

func (s *study) broken() string {
	if s.breaks == nil {
		return ""
	}
	return s.breaks.breaks
}

func (s *study) all() []*study { return append([]*study{s}, s.others...) }

func (q *inquiry) unpromised(s *study) error {
	return q.function.unpromised(q.function.shown(s.input))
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
		all := append(v.gapDoubts(), v.doubts...)
		i := slices.IndexFunc(all, d.same)
		if i < 0 {
			return goal{}, false
		}
		return v.doubtful(all[i]), true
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
		v.complete = true
		d, met, err := v.settleAll(ctx, nil)
		if len(met) > 0 && s != nil {
			if c, err := q.showOneOf(ctx, v, met); err != nil || c != nil {
				return nil, c, err
			}
		}
		if err != nil {
			return nil, nil, err
		}
		if d != nil {
			c, err := q.show(ctx, v, *d)
			return nil, c, err
		}
		if kept, err := v.keepsEachTurn(ctx); err != nil || !kept {
			return nil, nil, err
		}
		views = append(views, v)
	}
	return views, nil, nil
}

func (q *inquiry) show(ctx context.Context, v *view, d doubt) (*Case, error) {
	c, found, err := q.inputFor(ctx, v, d)
	switch {
	case err != nil:
		return nil, err
	case !found:
		return nil, v.unshown(ctx, d)
	}
	return &c, nil
}

func (q *inquiry) inputFor(ctx context.Context, v *view, d doubt) (Case, bool, error) {
	if v.shape != nil {
		return q.example(ctx, v.shape, v.how.each, q.wants(d))
	}
	return q.anywhere(ctx, v.how.each, q.wants(d))
}

func (v *view) unshown(ctx context.Context, d doubt) error {
	if v.shape == nil && len(v.q.function.slots()) > 0 {
		short := v.doubtful(d)
		short.conditions = append(short.conditions, v.q.totalAtMost(mostCells))
		if a := v.find(ctx, short, true); a.none() {
			return d.tooLong()
		}
	}
	return d.unshown()
}

func (q *inquiry) totalAtMost(most int64) Expr {
	total := numberOf(0)
	for _, l := range q.function.slots() {
		total = Apply(OpAdd, address, total, number64(l.Length))
	}
	return Apply(OpLe, Bool, total, numberOf(most))
}

func (q *inquiry) showOneOf(ctx context.Context, v *view, met []doubt) (*Case, error) {
	for _, d := range met {
		c, found, err := q.example(ctx, v.shape, v.how.each, q.wants(d))
		if err != nil {
			return nil, err
		}
		if found {
			return &c, nil
		}
	}
	return nil, nil
}

func (q *inquiry) closed(ctx context.Context, s shape) (*view, error) {
	each, ends := q.longest(s)
	doubted := false
	for ends {
		v, err := q.view(s, following{each: each, fixed: q.lengths(s), rules: q.plans}, 0)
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
		if !a.metValues() || !a.Found && doubted || each >= mostTurns {
			break
		}
		doubted = !a.Found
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
	free, err := q.freely()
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

func (q *inquiry) searchShort(ctx context.Context) (*Case, error) {
	var unshown []doubt
	var why error
	longer := func() (*Case, error) {
		c, tooHard, err := q.searchLonger(ctx, nil)
		if err == nil && c == nil && len(tooHard) > 0 && !q.function.loops() {
			c, _, err = q.searchLonger(ctx, tooHard)
		}
		if err == nil && c == nil {
			err = why
		}
		return c, err
	}
	for level := range int64(searchLength + 1) {
		for _, s := range q.shapes(level) {
			v, err := q.view(s, following{each: searchTurns, fixed: q.lengths(s)}, 0)
			if err != nil {
				return nil, err
			}
			d, met, undecided := v.settleAll(ctx, unshown)
			for d != nil {
				c, found, err := q.inputFor(ctx, v, *d)
				if err != nil {
					return nil, err
				}
				if found {
					return &c, nil
				}
				if why == nil {
					why = v.unshown(ctx, *d)
				}
				unshown = append(unshown, *d)
				d, met, undecided = v.settleAll(ctx, unshown)
			}
			c, err := q.showOneOf(ctx, v, met)
			if err != nil || c != nil {
				return c, err
			}
			if undecided != nil && len(met) == 0 {
				return longer()
			}
		}
	}
	return longer()
}

func (q *inquiry) searchLonger(ctx context.Context, only []doubt) (found *Case, tooHard []doubt, err error) {
	if len(q.function.slots()) == 0 {
		return nil, nil, nil
	}
	for _, cells := range []int64{fewCells, middleCells, mostCells} {
		v, err := q.view(nil, following{each: searchTurns, fixed: q.lengths(nil)}, cells+q.heldRoom())
		if err != nil {
			return nil, nil, err
		}
		calm := v.calm(ctx)
		for _, d := range v.doubts {
			if d.rule == nil && calm || slices.ContainsFunc(tooHard, d.same) || only != nil && !slices.ContainsFunc(only, d.same) {
				continue
			}
			q.doing = "finding out " + d.asks
			a := v.find(ctx, v.doubtful(d), only == nil)
			if !a.Found {
				if a.Undecided != "" {
					tooHard = append(tooHard, d)
				}
				continue
			}
			short := v.shortened(ctx, v.doubtful(d), a.Case)
			c, found, err := q.example(ctx, q.shapeOf(short), searchTurns, q.wants(d))
			if err != nil {
				return nil, nil, err
			}
			if !found {
				c = short
			}
			return &c, nil, nil
		}
	}
	return nil, tooHard, nil
}

func (v *view) shortened(ctx context.Context, g goal, c Case) Case {
	least, most := int64(0), v.q.shapeOf(c).total()
	for least < most {
		middle := (least + most) / 2
		shorter := goal{append(slices.Clip(g.conditions), v.q.totalAtMost(middle)), g.bound}
		if a := v.find(ctx, shorter, true); a.Found {
			c, most = a.Case, v.q.shapeOf(a.Case).total()
		} else {
			least = middle + 1
		}
	}
	return c
}

func (q *inquiry) confirmFollowed(ctx context.Context, c Case) (Verdict, error) {
	s, err := q.examineBare(c)
	if err != nil {
		return Verdict{}, err
	}
	c = s.input
	outcomes, err := q.run(ctx, []Case{c})
	if err != nil {
		return Verdict{}, err
	}
	if err := q.matchRun(s, outcomes[0], true); err != nil {
		return Verdict{}, err
	}
	if s.breaks == nil && s.run.open() {
		return Verdict{}, q.unpromised(s)
	}
	if s.breaks == nil {
		return Verdict{}, fmt.Errorf("Z3 found that %s breaks a rule, but by exact arithmetic it doesn't; %s", q.function.shown(c), ourMistake)
	}
	v := Verdict{Result: Broken, Breaks: s.breaks.breaks, Panics: s.breaks.isPanic(), Input: q.function.shownGiven(c)}
	if s.breaks.rule != nil {
		v.Gives = q.function.toldResults(c, outcomes[0])
	}
	return v, nil
}

func (q *inquiry) examineBare(c Case) (*study, error) {
	cases := []Case{c}
	if bare, differs := q.function.bare(c); differs {
		cases = []Case{bare, c}
	}
	var s *study
	for _, c := range cases {
		var err error
		if s, err = q.examine(c); err != nil {
			return nil, err
		}
		if err := q.study(s, mostRun); errors.Is(err, errTooLong) {
			return nil, q.function.unconfirmed(c)
		} else if err != nil {
			return nil, err
		}
		if s.breaks != nil {
			break
		}
	}
	return s, nil
}

func (q *inquiry) sameAs(s *study, run followed, real Outcome) error {
	f := q.function
	if err := f.fits(s.input, real); err != nil {
		return err
	}
	wrong := func(where, own, theirs string) error {
		return f.disagree("Proctor's own steps", where, "Proctor gets", s.input, own, theirs)
	}
	own := run.Outcome
	if own.Panic != real.Panic || own.Panic == "" && !own.Seen.equals(real.Seen, f.sees(s.input), f.Results, f.Returned, s.input.cells()) {
		return wrong("", f.toldResults(s.input, own), f.toldResults(s.input, real))
	}
	if len(own.Turns) != len(real.Turns) {
		return wrong(" on the turns of its loops", fmt.Sprint(len(own.Turns)), fmt.Sprint(len(real.Turns)))
	}
	if err := f.sameWatched(s.input, f.withoutRooms(own), f.withoutRooms(real)); err != nil {
		return err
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
		if r.Loop != t.Loop || !t.equals(r.Seen, sight{}, l.Variables, l.Lists, s.input.cells()) {
			return wrong(fmt.Sprintf(" at turn %d of all turns, in the loop %q", i+1, l.Line), l.told(t.Seen), l.told(r.Seen))
		}
	}
	return nil
}

func (s Seen) equals(other Seen, known sight, vars []Variable, lists []List, size int64) bool {
	if len(other.Values) != len(vars) || len(s.Values) != len(vars) || len(other.Items) != len(s.Items) || slices.Contains(other.Values, nil) {
		return false
	}
	s, other = known.with(vars, s.Values).seen(s, vars, lists), known.with(vars, other.Values).seen(other, vars, lists)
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
		return slices.EqualFunc(a, b, func(m, n *big.Int) bool { return m == nil || n != nil && m.Cmp(n) == 0 })
	}
	return slices.EqualFunc(s.Items, other.Items, same) && slices.EqualFunc(s.Memories, other.Memories, same)
}
