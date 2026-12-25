package discover

import (
	"cmp"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/bezmoradi/proctor/protocol/plural"
)

const (
	noSeed          = 0
	noSeedName      = "all"
	maxOrdersWalked = 100_000
	rowPrefix       = "gen"
	sequencePrefix  = "seq"
	rowsUnit        = "case"
	sequencesUnit   = "sequence"
)

type Search struct {
	Possible int    `json:"possible,omitempty"`
	AllTried bool   `json:"all_tried"`
	Sampled  string `json:"sampled,omitempty"`
}

func (s *Search) settle(c Counts) {
	s.AllTried = s.Possible > 0 && c.Generated == s.Possible && c.Executed+c.Duplicate == s.Possible
}

func (s Search) Text(unit string, c Counts) string {
	switch {
	case s.AllTried:
		return "all tried: every possible " + unit + " ran to a pass or a failure"
	case s.Possible > 0:
		return fmt.Sprintf("NOT all tried: %d of the %s didn't run to a pass or a failure", s.Possible-c.Executed-c.Duplicate, plural.Count(s.Possible, "possible "+unit))
	}
	return "a sample: " + s.Sampled
}

func caseID(prefix string, seed int64, n int) string {
	if seed == noSeed {
		return fmt.Sprintf("%s-%s-%d", prefix, noSeedName, n)
	}
	return fmt.Sprintf("%s-%d-%d", prefix, seed, n)
}

func seedLabel(seed int64) string {
	if seed == noSeed {
		return "all of"
	}
	return fmt.Sprintf("seed %d", seed)
}

func overBudget(limit int, unit string) string {
	return fmt.Sprintf("more %ss are possible than the %d budget.cases gives over the campaign's seeds", unit, limit)
}

type ranked struct {
	vals []value
	rank int
}

func (f *family) list(limit int) string {
	rows := []ranked{{}}
	for _, col := range f.cols {
		each, why := col.every(limit, rowsUnit)
		if why != "" {
			return why
		}
		if len(rows)*len(each) > limit {
			return overBudget(limit, rowsUnit)
		}
		next := make([]ranked, 0, len(rows)*len(each))
		for _, r := range rows {
			for i, v := range each {
				next = append(next, ranked{vals: append(slices.Clone(r.vals), v), rank: r.rank + i})
			}
		}
		rows = next
	}
	slices.SortStableFunc(rows, func(a, b ranked) int { return cmp.Compare(a.rank, b.rank) })
	f.listed = make([][]value, len(rows))
	for i, r := range rows {
		f.listed[i] = r.vals
	}
	return ""
}

func (c *column) every(limit int, unit string) ([]value, string) {
	switch d := c.dom; {
	case d.Int != nil:
		lo, hi := *d.Int.Min, *d.Int.Max
		if uint64(hi)-uint64(lo) >= uint64(limit) {
			return nil, overBudget(limit, unit)
		}
		var out []value
		for i := range int(hi-lo) + 1 {
			out = append(out, value{num: lo + int64(i)})
		}
		from := nearestZero(lo, hi)
		slices.SortStableFunc(out, func(a, b value) int { return cmp.Compare(distance(a.num, from), distance(b.num, from)) })
		return out, ""
	case d.Enum != nil:
		out := make([]value, len(d.Enum.Values))
		for i := range out {
			out[i] = value{index: i}
		}
		return out, ""
	case d.List != nil:
		return c.everyList(limit, unit)
	case d.File != nil:
		return nil, "the edits of the file in " + c.name + " can't be listed"
	}
	return nil, "the texts " + c.name + " can hold can't be listed"
}

func distance(n, from int64) uint64 {
	if n < from {
		return uint64(from) - uint64(n)
	}
	return uint64(n) - uint64(from)
}

func (c *column) everyList(limit int, unit string) ([]value, string) {
	each, why := c.item().every(limit, unit)
	if why != "" {
		return nil, why
	}
	var out []value
	level := [][]value{{}}
	for n := 0; ; n++ {
		if n >= *c.dom.List.Min {
			for _, items := range level {
				out = append(out, value{items: items})
			}
		}
		if len(out) > limit {
			return nil, overBudget(limit, unit)
		}
		if n == *c.dom.List.Max {
			return out, ""
		}
		if len(level)*len(each) > limit {
			return nil, overBudget(limit, unit)
		}
		next := make([][]value, 0, len(level)*len(each))
		for _, items := range level {
			for _, v := range each {
				next = append(next, append(slices.Clone(items), v))
			}
		}
		level = next
	}
}

type order struct {
	ops, have []string
}

func (en *seqEntry) list(limit int) string {
	steps := map[string][]string{}
	for _, id := range en.cfg.Operations {
		toks, why := en.everyStep(id, limit)
		if why != "" {
			return why
		}
		steps[id] = toks
	}
	var out [][]string
	level := []order{{have: en.setup}}
	walked := 0
	for n := 1; n <= en.cfg.Length.Max; n++ {
		var next []order
		for _, o := range level {
			for _, id := range en.cfg.Operations {
				op := en.ops[id]
				if op == nil || !en.fits(op, o.have) {
					continue
				}
				if walked += len(steps[id]); walked > maxOrdersWalked {
					return fmt.Sprintf("its operations have more than %d orders to look through", maxOrdersWalked)
				}
				for _, tok := range steps[id] {
					ops := append(slices.Clone(o.ops), tok)
					next = append(next, order{ops: ops, have: append(slices.Clone(o.have), op.saves...)})
					if n >= en.cfg.Length.Min && en.check(ops) == "" {
						out = append(out, ops)
					}
				}
				if len(out) > limit {
					return overBudget(limit, sequencesUnit)
				}
			}
		}
		level = next
	}
	if len(out) == 0 {
		return "no order of its operations can run"
	}
	en.listed = out
	return ""
}

func (en *seqEntry) everyStep(op string, limit int) ([]string, string) {
	steps := []seqStep{{op: op, args: map[string]value{}}}
	for _, name := range en.argNames(op) {
		each, why := en.cols[name].every(limit, sequencesUnit)
		if why != "" {
			return nil, why
		}
		if len(steps)*len(each) > limit {
			return nil, overBudget(limit, sequencesUnit)
		}
		next := make([]seqStep, 0, len(steps)*len(each))
		for _, s := range steps {
			for _, v := range each {
				args := maps.Clone(s.args)
				args[name] = v
				next = append(next, seqStep{op: op, args: args})
			}
		}
		steps = next
	}
	toks, err := en.tokens(steps)
	if err != nil {
		return nil, err.Error()
	}
	return toks, ""
}

type searched struct {
	name string
	Search
}

func searchedFrom(list []searched, unit string, seeds []string) string {
	var all, part []string
	sampled := false
	for _, s := range list {
		switch {
		case s.AllTried:
			all = append(all, s.name)
		case s.Possible > 0:
			part = append(part, s.name)
		default:
			sampled = true
		}
	}
	var said []string
	switch {
	case len(all) == len(list) && len(list) > 0:
		return "every possible " + unit
	case len(all) > 0:
		said = append(said, "every possible "+unit+" of "+strings.Join(all, ", "))
	}
	if len(part) > 0 {
		said = append(said, "not every possible "+unit+" of "+strings.Join(part, ", "))
	}
	if sampled {
		rest := ""
		if len(said) > 0 {
			rest = "the others "
		}
		said = append(said, rest+fromSeeds(seeds))
	}
	return strings.Join(said, ", ")
}
