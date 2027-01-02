package proof

import (
	"fmt"
	"slices"
	"strings"
	"unicode"
)

const beforeCall = "before("

type plan struct {
	by        string
	loop      *Loop
	place     Place
	listed    bool
	keeps     []rule
	decreases *rule
	own       []Expr
	tested    []Variable
	limits    []Expr
	assigned  []Variable
}

func parseLoops(entries []LoopRules, reader Reader) ([]plan, error) {
	out := make([]plan, len(entries))
	for i, e := range entries {
		where := fmt.Sprintf("loops[%d]", i)
		var err error
		if out[i].keeps, err = parseRules(where+".keeps", e.Keeps, reader); err != nil {
			return nil, err
		}
		if e.Decreases == "" {
			continue
		}
		r := rule{where: where + ".decreases", text: e.Decreases}
		if r.term, err = readTerm(e.Decreases, reader); err != nil {
			return nil, r.refusal(err)
		}
		out[i].decreases = &r
	}
	return out, nil
}

func (f Function) allLoops() []Step {
	var out []Step
	anyStep(f.Steps, func(s Step) bool {
		if s.Kind == StepLoop && s.Loop != nil {
			out = append(out, s)
		}
		return false
	})
	return out
}

func withoutSpace(line string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) {
			return -1
		}
		return r
	}, line)
}

func (q *inquiry) matchLoops(entries []LoopRules, given []plan) error {
	q.plans = map[int]*plan{}
	loops := q.function.allLoops()
	for _, s := range loops {
		if q.plans[s.Loop.Number] != nil {
			return fmt.Errorf("%s: the loop %q stands twice in the translated function; %s", s.Place, s.Loop.Line, ourMistake)
		}
		q.plans[s.Loop.Number] = &plan{by: q.function.By, loop: s.Loop, place: s.Place, tested: numbersIn(s.Condition), limits: constantsIn(s.Condition), assigned: targets(slices.Concat(s.Loop.Test, s.Body, s.Loop.After))}
	}
	for i, e := range entries {
		line := withoutSpace(e.Loop)
		var same []*plan
		for _, s := range loops {
			if s.Loop.Called == "" && withoutSpace(s.Loop.Line) == line {
				same = append(same, q.plans[s.Loop.Number])
			}
		}
		nth, all := 0, 0
		for k, o := range entries {
			if withoutSpace(o.Loop) == line {
				all++
				if k < i {
					nth++
				}
			}
		}
		if len(same) != all {
			if err := q.supported(); err != nil {
				return err
			}
			return &Refusal{RuleText, fmt.Sprintf("loops[%d] %q: %s", i, e.Loop, q.unmatched(line, loops, len(same), all))}
		}
		same[nth].listed, same[nth].keeps, same[nth].decreases = true, given[i].keeps, given[i].decreases
		if err := same[nth].bind(q.function); err != nil {
			return err
		}
	}
	return nil
}

func (q *inquiry) unmatched(line string, loops []Step, have, given int) string {
	if have > 0 {
		times := fmt.Sprintf("%d loops", have)
		if have == 1 {
			times = "1 loop"
		}
		entries := fmt.Sprintf("%d entries", have)
		if have == 1 {
			entries = "1 entry"
		}
		return fmt.Sprintf("%s has %s with this line, so give %s with it, in the order of the code, not %d", q.name, times, entries, given)
	}
	var lines []string
	for _, s := range loops {
		if s.Loop.Called != "" {
			if withoutSpace(s.Loop.Line) == line {
				return fmt.Sprintf("%s has no loop with this line; the loop with this line is in %s, and a loop in a called function takes no rules", q.name, s.Loop.Called)
			}
			continue
		}
		if shown := fmt.Sprintf("%q", s.Loop.Line); !slices.Contains(lines, shown) {
			lines = append(lines, shown)
		}
	}
	known := "no loop"
	if len(lines) > 0 {
		known = strings.Join(lines, ", ")
	}
	return fmt.Sprintf("%s has no loop with this line; it has %s", q.name, known)
}

func (p *plan) rules() []rule {
	if p.decreases == nil {
		return p.keeps
	}
	return append(slices.Clip(p.keeps), *p.decreases)
}

func (p *plan) bind(f Function) error {
	names := f.atLoop(p.loop, p.rules()).before()
	names.unread = f.Unread
	if err := bindRules(p.keeps, names); err != nil {
		return err
	}
	if d := p.decreases; d != nil {
		names.where, d.term = d.where, names.settled(d.term)
		var err error
		if d.expr, d.accesses, err = bindAs(d.term, names, numberKind, "decreases must be a number"); err != nil {
			return d.refusal(err)
		}
	}
	return nil
}

func (f Function) atLoop(l *Loop, rules []rule) Function {
	out := Function{Params: l.Variables, Given: l.Lists, Memories: f.Memories, Free: f.Free}
	names := func(t Term) bool { return strings.HasPrefix(t.Name, beforeCall) }
	if !slices.ContainsFunc(rules, func(r rule) bool { return anyTerm(r.term, names) }) {
		return out
	}
	out.Params, out.Given, out.Memories = slices.Clone(out.Params), slices.Clone(out.Given), slices.Clone(out.Memories)
	for _, p := range f.Params {
		out.Params = append(out.Params, p.asGiven())
	}
	for _, m := range f.Memories {
		out.Memories = append(out.Memories, m.asGiven())
	}
	for _, x := range f.Given {
		out.Given = append(out.Given, x.asGiven())
	}
	return out
}

func asGiven(name string) string {
	if name == "" {
		return ""
	}
	return beforeCall + name + ")"
}

func allGiven(names []string) []string {
	out := make([]string, len(names))
	for i, n := range names {
		out[i] = asGiven(n)
	}
	return out
}

func (v Variable) asGiven() Variable {
	v.Name, v.Within, v.Aliases = asGiven(v.Name), asGiven(v.Within), allGiven(v.Aliases)
	return v
}

func (l List) asGiven() List {
	l.Name, l.Within, l.Aliases = asGiven(l.Name), asGiven(l.Within), allGiven(l.Aliases)
	l.Start, l.Length, l.Capacity, l.Set = asGiven(l.Start), asGiven(l.Length), asGiven(l.Capacity), asGiven(l.Set)
	l.Items = slices.Clone(l.Items)
	for i := range l.Items {
		l.Items[i] = l.Items[i].renamed(asGiven)
	}
	return l
}
