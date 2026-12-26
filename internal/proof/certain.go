package proof

import (
	"math/big"
	"slices"
)

const mostGrowths = 512

func apartTerms(t Term) []Term {
	var out []Term
	anyTerm(t, func(t Term) bool {
		if t.Op == "apart" {
			out = append(out, t)
		}
		return false
	})
	return out
}

func (f followed) opened() []pick {
	return slices.DeleteFunc(slices.Clone(f.picks), func(p pick) bool { return !p.open })
}

func (q *inquiry) certain(s *study, real Outcome) (bool, error) {
	if s.breaks == nil || s.breaks.rule == nil || !s.run.open() {
		return true, nil
	}
	sharing := apartTerms(s.breaks.rule.term)
	if len(sharing) == 0 {
		return true, nil
	}
	ends, err := q.picked(s, []picker{leastPick, widestPick})
	if err != nil || len(ends) < 2 {
		return false, err
	}
	least, widest := ends[0], ends[1]
	if opened := least.run.opened(); len(opened) == 1 && len(widest.run.opened()) == 1 {
		return q.breaksForEvery(s, real, opened[0].number, widest.run.opened()[0].number)
	}
	for _, o := range ends {
		if q.sameAs(s, o.run, real) != nil || o.broken() != s.broken() {
			return false, nil
		}
	}
	for _, t := range sharing {
		one, err := known(least.after).calculate(t)
		if err != nil {
			return false, nil
		}
		other, err := known(widest.after).calculate(t)
		if err != nil || one.truth != other.truth {
			return false, nil
		}
	}
	return true, nil
}

func (q *inquiry) breaksForEvery(s *study, real Outcome, least, most *big.Int) (bool, error) {
	if new(big.Int).Sub(most, least).Cmp(big.NewInt(mostGrowths)) > 0 {
		return false, nil
	}
	var all []picker
	for n := least; n.Cmp(most) <= 0; n = plus(n, 1) {
		all = append(all, shownPick(n))
	}
	runs, err := q.picked(s, all)
	return err == nil && len(runs) == len(all) && !slices.ContainsFunc(runs, func(o *study) bool {
		return q.sameAs(s, o.run, real) == nil && o.broken() != s.broken()
	}), err
}
