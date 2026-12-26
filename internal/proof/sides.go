package proof

import (
	"errors"
	"fmt"
	"math/big"
	"slices"
)

const (
	mostTries = 40
	nearBy    = 9
)

type choice struct {
	when, met Expr
	of        *Expr
}

func choicesIn(e Expr) []choice {
	if e.Op == OpEvery {
		return nil
	}
	var out []choice
	for i, a := range e.Args {
		for _, c := range choicesIn(a) {
			out = append(out, choice{e.reaches(i, c.when), c.met, c.of})
		}
	}
	if e.Op == OpChoose {
		out = append(out, choice{Truth(true), e.Args[0], &e.Args[0]})
	}
	return out
}

func (w *walker) choices(e Expr, st state, at Place) error {
	if w.by == "" {
		return nil
	}
	for _, c := range choicesIn(e) {
		for _, yes := range []bool{true, false} {
			met := c.met
			if !yes {
				met = Not(met)
			}
			taken, err := resolve(Both(c.when, met), st.vars)
			if err != nil {
				return err
			}
			taken = Both(*st.live, taken)
			if w.fold {
				taken = simplify(taken, w.stores)
			}
			if !isZero(taken) {
				w.sides = append(w.sides, side{taken: taken, place: at, yes: yes, turn: w.turn, of: c.of})
			}
		}
	}
	return nil
}

func (v visit) sameSide(o visit) bool {
	return v.place == o.place && v.yes == o.yes && v.of == o.of
}

func (s side) what() string {
	switch {
	case s.of != nil:
		return "one side of the choose at " + s.place.String()
	case s.grows:
		return "the branch at " + s.place.String() + " where a list needs more room"
	}
	return "the branch at " + s.place.String()
}

func (s side) unknownInput(a Answer) string {
	return fmt.Sprintf("which input takes %s: %s", s.what(), a.Undecided)
}

func (q *inquiry) varySides(sides []side) error {
	v, done := varier{q, newChooser(q.function, nil)}, []visit(nil)
	for _, s := range sides {
		if slices.ContainsFunc(done, s.sameSide) {
			continue
		}
		done = append(done, s.visit)
		var met []*study
		for _, x := range q.studies {
			if x.allowed && x.ran && x.run.covers(cover{visit: s.visit}) {
				met = append(met, x)
			}
		}
		if len(met) == 0 || len(met) >= casesForEachSide {
			continue
		}
		for n := range casesForEachSide - len(met) {
			if err := v.vary(s.visit, met[n%len(met)].input, n%2 == 0); err != nil {
				return err
			}
		}
	}
	return nil
}

type varier struct {
	*inquiry
	*chooser
}

type spot struct{ memory, at int }

func (f Function) plainSpots() []spot {
	var out []spot
	for i, p := range f.Params {
		if !slices.ContainsFunc(f.slots(), func(l List) bool { return l.has(p.Name) }) {
			out = append(out, spot{-1, i})
		}
	}
	return out
}

func (f Function) itemSpots(c Case) []spot {
	var out []spot
	for i, m := range f.Memories {
		if slices.ContainsFunc(f.textItems(), func(t Item) bool { return t.Memory == m.Name || t.Length == m.Name }) {
			continue
		}
		for at := range c.Memories[i] {
			out = append(out, spot{i, at})
		}
	}
	return out
}

func (q varier) vary(s visit, c Case, near bool) error {
	spots, tries := append(q.function.plainSpots(), q.function.itemSpots(c)...), mostTries
	var change func([]spot) error
	change = func(some []spot) error {
		if len(some) == 0 || tries == 0 {
			return nil
		}
		tries--
		other := q.changed(c, some, near)
		switch takes, err := q.takes(s, other); {
		case err != nil:
			return err
		case takes:
			c = other
			return nil
		case len(some) == 1:
			return nil
		}
		half := len(some) / 2
		if err := change(some[:half]); err != nil {
			return err
		}
		return change(some[half:])
	}
	if err := change(spots); err != nil {
		return err
	}
	if slices.ContainsFunc(q.studies, func(x *study) bool { return x.input.equals(c) }) {
		return nil
	}
	return q.learn(c)
}

func (c Case) equals(o Case) bool {
	same := func(a, b Memory) bool {
		return slices.EqualFunc(a, b, func(x, y *big.Int) bool { return x.Cmp(y) == 0 })
	}
	return same(c.Values, o.Values) && slices.EqualFunc(c.Memories, o.Memories, same)
}

func (q varier) changed(c Case, some []spot, near bool) Case {
	out := Case{Values: slices.Clone(c.Values)}
	for _, m := range c.Memories {
		out.Memories = append(out.Memories, slices.Clone(m))
	}
	for _, s := range some {
		numbers, of := out.Values, Type{}
		if s.memory < 0 {
			of = q.function.Params[s.at].Type
		} else {
			numbers, of = out.Memories[s.memory], q.function.Memories[s.memory].Type.item()
		}
		wish := q.number(of)
		if near && !of.IsBool() {
			by := int64(1 + q.source.Uint64()%nearBy)
			wish = append(fitting(of, []*big.Int{plus(numbers[s.at], by)}), wish)[0]
		}
		numbers[s.at] = wish
	}
	return out
}

func (q varier) takes(s visit, c Case) (bool, error) {
	if err := q.function.holdsCase(c); err != nil {
		return false, err
	}
	met, err := q.function.meets(q.requires, c)
	switch {
	case errors.Is(err, errTooMuch):
		return false, nil
	case err != nil:
		return false, q.forInput(c, err)
	case !met:
		return false, nil
	}
	run, err := q.function.follow(q.stopped, c, mostRun, leastPick)
	switch {
	case errors.Is(err, errTooLong):
		return false, nil
	case err != nil:
		return false, q.forInput(c, err)
	}
	return run.covers(cover{visit: s}), nil
}
