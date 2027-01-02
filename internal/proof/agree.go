package proof

import (
	"context"
	"errors"
	"fmt"
	"math/big"
	"slices"
	"strings"
)

const (
	fewCells      = 12
	itemsAsked    = 4
	sidedTurns    = 3
	manyCells     = 2048
	middleCells   = 32
	mostAdded     = 100
	mostUndecided = 3
	mostTold      = 300
)

type column struct {
	expr  Expr
	check func(*study, *big.Int) error
}

func (q *inquiry) compareFollowed(ctx context.Context, views []*view) (Verdict, error) {
	if !slices.ContainsFunc(q.studies, func(s *study) bool { return s.allowed }) {
		return Verdict{}, errors.New(noInputSeen)
	}
	q.doing, q.settled = comparing, q.meter.asked
	var used []Expr
	for _, v := range views {
		used = append(used, v.expressions()...)
		if v.divided {
			for _, p := range v.alone {
				used = append(used, p.expressions()...)
			}
		}
	}
	if err := q.checkBoth(ctx, used); err != nil {
		return Verdict{}, err
	}
	if err := q.checkRules(ctx, chooseLists); err != nil {
		return Verdict{}, err
	}
	if err := q.addSides(ctx, views); err != nil {
		return Verdict{}, err
	}
	if err := q.addMistaken(ctx, views[len(views)-1], q.learn); err != nil {
		return Verdict{}, err
	}
	if err := q.addWritten(ctx, views[len(views)-1], q.learn); err != nil {
		return Verdict{}, err
	}
	if err := q.runAll(ctx); err != nil {
		return Verdict{}, err
	}
	q.doing = comparing
	most, met := q.mostTop()
	if !met {
		return Verdict{}, q.function.uncompared()
	}
	for _, v := range views {
		if err := v.agree(ctx, most); err != nil {
			return Verdict{}, err
		}
	}
	agreed := 0
	for _, s := range q.studies {
		if s.compared {
			agreed++
		}
		if s.allowed && s.ran && !s.compared && s.run.top <= most {
			return Verdict{}, fmt.Errorf("no formula covers %s, which meets requires; %s", q.function.shown(s.input), ourMistake)
		}
		if s.breaks != nil {
			return Verdict{}, fmt.Errorf("Z3 found no input that breaks %s, but %s does; %s", s.breaks.name(), q.function.shown(s.input), ourMistake)
		}
	}
	return Verdict{Result: Proven, Cases: agreed}, nil
}

func (q *inquiry) mostTop() (most int64, met bool) {
	for _, s := range q.studies {
		if s.allowed && s.ran && (!met || s.run.top+mostAdded < most) {
			most, met = s.run.top+mostAdded, true
		}
	}
	return most, met
}

func (v *view) expressions() []Expr {
	out := slices.Clone(v.requires)
	for _, d := range v.definitions {
		out = append(out, d.Value)
	}
	for _, d := range v.doubts {
		out = append(out, d.reached)
		if d.rule != nil {
			out = append(out, d.broken)
		}
	}
	return out
}

func (q *inquiry) learn(c Case) error {
	err := q.tryLearning(c)
	if errors.Is(err, errTooLong) {
		return q.function.unfinished(q.function.shown(c) + " " + tooManySteps())
	}
	return err
}

func (q *inquiry) tryLearning(c Case) error {
	s, err := q.examine(c)
	if err != nil {
		return err
	}
	if err := q.study(s, mostRun); err != nil {
		return q.forInput(c, err)
	}
	return nil
}

func (q *inquiry) addSides(ctx context.Context, views []*view) error {
	met := map[visit]bool{}
	for _, x := range q.studies {
		for _, s := range x.all() {
			for _, side := range s.run.visits {
				met[side] = met[side] || s.allowed
			}
		}
	}
	for _, v := range slices.Backward(views) {
		for _, s := range v.sides {
			if met[s.visit] || s.turn > sidedTurns {
				continue
			}
			found, err := q.learnSide(ctx, v, s)
			if err != nil {
				return err
			}
			met[s.visit] = found
		}
	}
	for _, v := range views {
		if err := q.varySides(v.sides); err != nil {
			return err
		}
	}
	return nil
}

func (q *inquiry) learnSide(ctx context.Context, v *view, s side) (bool, error) {
	q.doing = "looking for an input that takes " + s.what()
	taken := v.allowed(goal{conditions: []Expr{s.taken}})
	for _, cells := range append(v.rooms(), manyCells, 0) {
		if cells > 0 && len(q.function.Memories) == 0 {
			continue
		}
		shown, err := q.view(v.shape, v.how, cells)
		if err != nil {
			return false, err
		}
		a := shown.find(ctx, taken, false)
		switch {
		case a.Undecided != "" && cells > 0 && cells < v.roomy():
		case a.Undecided != "":
			return false, q.function.unfinished(s.unknownInput(a))
		case a.Found && cells == 0 && len(q.function.Memories) > 0:
			return false, q.function.unfinished(s.what() + " is taken only with lists too long to run")
		case a.Found:
			return true, q.learn(a.Case)
		}
	}
	return false, nil
}

func (v *view) roomy() int64 {
	if v.shape != nil {
		return v.shape.roomy() + v.q.heldRoom()
	}
	return mostCells + v.q.heldRoom()
}

func (v *view) rooms() []int64 {
	if few := fewCells + v.q.heldRoom(); few < v.roomy() && len(v.q.function.Memories) > 0 {
		return []int64{few, v.roomy()}
	}
	return []int64{v.roomy()}
}

func (q *inquiry) addMistaken(ctx context.Context, v *view, learn func(Case) error) error {
	if fewInputs(q.function.Params) {
		return nil
	}
	var shown []*view
	for _, cells := range v.rooms() {
		s, err := q.view(v.shape, v.how, cells)
		if err != nil {
			return err
		}
		shown = append(shown, s)
	}
	undecided := 0
	for _, wrong := range wrongReadings() {
		definitions, goals := misread(wrong, shown[0].definitions, shown[0].doubts)
		for _, g := range goals {
			if undecided == mostUndecided {
				return nil
			}
			a := mistakenIn(ctx, shown, definitions, g)
			if a.Undecided != "" {
				undecided++
			}
			if a.Found {
				if err := learn(a.Case); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

func mistakenIn(ctx context.Context, shown []*view, definitions []Definition, wrong Expr) Answer {
	var a Answer
	for _, s := range shown {
		other := *s
		other.definitions = definitions
		if a = other.find(ctx, other.allowed(goal{conditions: []Expr{wrong, Not(s.opened())}}), true); a.Found {
			return a
		}
	}
	return a
}

func (q *inquiry) runAll(ctx context.Context) error {
	var ended []*study
	var cases []Case
	for _, s := range q.studies {
		if s.ran {
			ended, cases = append(ended, s), append(cases, s.input)
		}
	}
	outcomes, err := q.run(ctx, cases)
	if err != nil {
		return err
	}
	for i, s := range ended {
		if err := q.matchRun(s, outcomes[i], false); err != nil {
			return err
		}
	}
	return nil
}

func (v *view) agree(ctx context.Context, most int64) error {
	var short, middle, long []*study
	for _, s := range v.q.studies {
		if at := v.misplaced(s.input); at != "" && s.ran && !s.compared {
			return fmt.Errorf("%s of an input lies where the formula doesn't expect it; %s", at, ourMistake)
		}
		if !s.ran || s.compared || v.shape != nil && !slices.Equal(v.shape, v.q.shapeOf(s.input)) {
			continue
		}
		for _, o := range s.all() {
			switch top := o.run.top; {
			case top > most:
				continue
			case top <= fewCells+v.q.heldRoom():
				short = append(short, o)
			case top <= middleCells:
				middle = append(middle, o)
			default:
				long = append(long, o)
			}
			if v.divided {
				if err := v.samePath(o); err != nil {
					return err
				}
			}
		}
	}
	if err := v.agreeOn(ctx, short, append(v.outcomes(), v.rules()...)); err != nil {
		return err
	}
	if err := v.agreeOn(ctx, middle, v.outcomes()); err != nil {
		return err
	}
	return v.agreeOn(ctx, long, v.outcomes())
}

func (v *view) misplaced(c Case) string {
	for i, p := range v.q.function.Params {
		fixed, ok := v.how.fixed[p.Name]
		if ok && fixed.Number.Cmp(c.Values[i]) != 0 && slices.ContainsFunc(v.q.function.slots(), func(l List) bool { return l.Start == p.Name }) {
			return p.Name
		}
	}
	return ""
}

func (v *view) agreeOn(ctx context.Context, studies []*study, columns []column) error {
	if len(studies) == 0 {
		return nil
	}
	f := v.q.function
	t := Table{Inputs: f.inputs(), Definitions: v.definitions, Memories: f.Memories}
	for _, s := range studies {
		t.Cells = max(t.Cells, int(s.run.top))
	}
	for _, a := range v.anys {
		t.Inputs = append(t.Inputs, a.Variable)
	}
	for _, s := range studies {
		c := f.padded(s.input, t.Cells)
		at, err := v.evaluated(s.input, nil, s.run.picks)
		if err != nil {
			return err
		}
		for _, a := range v.anys {
			n := new(big.Int)
			if picked, ok := at.env[a.Name]; ok {
				n = picked.number
			}
			c.Values = append(c.Values, n)
		}
		t.Cases = append(t.Cases, c)
	}
	t.want(v.opened())
	for _, c := range columns {
		t.want(c.expr)
	}
	table, err := v.q.table(ctx, t)
	if err != nil {
		return err
	}
	for n, s := range studies {
		if err := v.q.stopped(); err != nil {
			return err
		}
		if table[n][0].Sign() != 0 {
			continue
		}
		for i, c := range columns {
			if err := c.check(s, table[n][i+1]); err != nil {
				return err
			}
		}
		s.compared = true
	}
	return nil
}

func (t *Table) want(e Expr) {
	v := Variable{Name: fmt.Sprintf("wanted@%d", len(t.Wanted)), Type: e.Type}
	t.Definitions = append(slices.Clip(t.Definitions), Definition{v, countedWithin(e, int64(t.Cells))})
	t.Wanted = append(t.Wanted, v)
}

func (f Function) padded(c Case, cells int) Case {
	out := Case{Values: slices.Clone(c.Values)}
	if f.Free.Name != "" {
		out.Values = append(out.Values, big.NewInt(c.cells()))
	}
	for _, m := range c.Memories {
		m = slices.Clone(m)
		for len(m) < cells {
			m = append(m, new(big.Int))
		}
		out.Memories = append(out.Memories, m)
	}
	return out
}

func (v *view) disagree(s *study, what string, formula, exact any) error {
	return fmt.Errorf("Proctor's formula and its own steps disagree: for %s, %s is %v in the formula and %v by exact arithmetic; %s", v.q.function.shown(s.input), what, formula, exact, ourMistake)
}

func (v *view) truth(what string, e Expr, exact func(*study) (held, known bool)) column {
	return column{e, func(s *study, n *big.Int) error {
		held, known := exact(s)
		if !known || held == (n.Sign() != 0) {
			return nil
		}
		return v.disagree(s, what, !held, held)
	}}
}

func (v *view) outcomes() []column {
	f := v.q.function
	out := []column{v.truth("whether it returns", v.returned, func(s *study) (bool, bool) { return s.run.Panic == "", true })}
	for _, d := range v.doubts {
		if d.rule == nil {
			out = append(out, v.truth("whether "+d.breaks, d.reached, func(s *study) (bool, bool) {
				return s.run.Panic != "" && panicAt(s.run.Panic, s.run.or, s.run.at) == d.breaks, true
			}))
		}
	}
	for i, r := range v.results {
		out = append(out, column{r, func(s *study, n *big.Int) error {
			if s.run.Panic != "" || n.Cmp(s.run.Values[i]) == 0 {
				return nil
			}
			return v.disagree(s, f.Results[i].Name, n, s.run.Values[i])
		}})
	}
	at := 0
	for _, l := range f.Returned {
		start := slices.IndexFunc(f.Results, func(r Variable) bool { return r.Name == l.Start })
		for _, item := range l.Items {
			if start >= 0 && len(v.results) > 0 {
				out = append(out, v.itemColumns(l, item, v.results[start], at)...)
			}
			at += item.entries()
		}
	}
	return out
}

func (v *view) itemColumns(l List, item Item, start Expr, at int) []column {
	return v.columnsAt(l.Name, item, start, at, func(s *study) int64 { return int64(len(s.run.Items[at])) })
}

func (v *view) columnsAt(name string, item Item, start Expr, at int, count func(*study) int64) []column {
	var out []column
	ask := func(what string, memory string, from Expr, entry int, count func(*study) int64) {
		for k := range itemsAsked {
			out = append(out, column{simplify(itemAt(v.ends[memory], from, numberOf(int64(k))), v.stores), func(s *study, n *big.Int) error {
				if s.run.Panic != "" || int64(k) >= count(s) || n.Cmp(s.run.Items[entry][k]) == 0 {
					return nil
				}
				return v.disagree(s, fmt.Sprintf(what, name, k, item.Name), n, s.run.Items[entry][k])
			}})
		}
	}
	if item.isPlain() {
		ask("%s[%d]%s", item.Memory, start, at, count)
		return out
	}
	ask("len(%s[%d]%s)", item.Length, start, at, count)
	first := itemAt(v.ends[item.Memory], start, numberOf(0))
	inFirst := func(s *study) int64 {
		if count(s) == 0 {
			return 0
		}
		return s.run.Items[at][0].Int64()
	}
	if item.isText() {
		ask("byte %[2]d of the texts%[3]s of %[1]s", item.Text, first, at+1, inFirst)
		return out
	}
	ask("whether %s[%d]%s isn't nil", item.Set, start, at+1, count)
	entry := at + 2
	for _, inner := range item.Items {
		out = append(out, v.columnsAt(name+"[0]"+item.Name, inner, first, entry, inFirst)...)
		entry += inner.entries()
	}
	return out
}

func (v *view) rules() []column {
	var out []column
	for i, r := range v.q.requires {
		out = append(out, v.truth(r.text, v.requires[i], func(s *study) (bool, bool) {
			return exactly(r, s.names, s.run.top)
		}))
	}
	for _, d := range v.doubts {
		if d.rule != nil && d.access == nil {
			out = append(out, v.truth("whether "+d.rule.text+" is broken", d.broken, func(s *study) (bool, bool) {
				if s.run.Panic != "" {
					return false, false
				}
				held, known := exactly(*d.rule, s.after, s.run.top)
				return !held, known
			}))
		}
	}
	return out
}

func exactly(r rule, names map[string]amount, cells int64) (held, isKnown bool) {
	vs := known(names)
	a, err := vs.calculate(r.term)
	return a.truth, err == nil && *vs.reach <= cells
}

func countedWithin(e Expr, cells int64) Expr {
	if len(e.Args) == 0 {
		return e
	}
	if e.Op == OpEvery && len(e.Args) == 2 {
		if rule := e.Args[1]; rule.Op == OpEq && rule.Args[0].Op == OpCount && rule.Args[1].Op == OpCount {
			out := Truth(true)
			for _, c := range rule.Args {
				for at := range cells {
					value := Apply(OpItem, c.Args[0].Type.item(), c.Args[0], numberOf(at))
					same := countedWithin(replaced(rule, e.Args[0].Name, value), cells)
					out = Both(out, Either(Not(insideOf(c, at)), same))
				}
			}
			return out
		}
	}
	args := make([]Expr, len(e.Args))
	for i, a := range e.Args {
		args[i] = countedWithin(a, cells)
	}
	e.Args = args
	if e.Op != OpCount {
		return e
	}
	out := numberOf(0)
	for at := range cells {
		same := Both(insideOf(e, at), Apply(OpEq, Bool, Apply(OpItem, e.Args[3].Type, e.Args[0], numberOf(at)), e.Args[3]))
		out = Apply(OpAdd, address, out, Apply(OpChoose, address, same, numberOf(1), numberOf(0)))
	}
	return out
}

func insideOf(count Expr, at int64) Expr {
	start, length := count.Args[1], count.Args[2]
	return Both(Apply(OpLe, Bool, start, numberOf(at)), Apply(OpLt, Bool, numberOf(at), Apply(OpAdd, address, start, length)))
}

func (f Function) shown(c Case) string {
	given := f.shownGiven(c)
	for i := range given {
		given[i].Value = shortened(given[i].Value)
	}
	told := toldInputs(given)
	if told == "" {
		return "a call without parameters"
	}
	return told
}

func shortened(told string) string {
	if len(told) <= mostTold {
		return told
	}
	cut := strings.LastIndex(told[:mostTold], ", ")
	if cut < 0 {
		return told
	}
	return fmt.Sprintf("%s, … (%d more characters)", told[:cut], len(told)-cut)
}

func (f Function) toldResults(c Case, o Outcome) string {
	if o.Panic != "" {
		return panicName(o.Panic)
	}
	told := toldInputs(f.shownResults(c, o))
	if told == "" {
		return "an ordinary return"
	}
	return told
}

func toldInputs(list []Input) string {
	out := make([]string, len(list))
	for i, in := range list {
		out[i] = in.String()
	}
	return strings.Join(out, ", ")
}

func (l *Loop) told(s Seen) string {
	if len(s.Values) != len(l.Variables) {
		return fmt.Sprintf("%d values", len(s.Values))
	}
	var out []string
	for i, v := range l.Variables {
		out = append(out, v.told()+" = "+s.Values[i].String())
	}
	for i, items := range s.Items {
		out = append(out, fmt.Sprintf("items %d = %v", i, items))
	}
	return strings.Join(out, ", ")
}

func (v Variable) told() string {
	if strings.Contains(v.Name, "~") && len(v.Aliases) > 0 {
		return v.Aliases[0]
	}
	return v.Name
}
