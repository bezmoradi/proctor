package proof

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
)

const mostAsked = 32

type Another struct {
	Input     []Input
	Gives     string
	Accepts   []Input
	OnlyThis  int
	Undecided int
	Why       string
	Said      bool
	Unsaid    []string
}

type told struct {
	name  string
	value amount
}

func (q *inquiry) another(ctx context.Context) *Another {
	q.doing = "looking for another result that ensures accepts"
	said, unsaid := q.outputs()
	out := &Another{Said: len(said) > 0, Unsaid: unsaid}
	if len(said) == 0 {
		return out
	}
	if err := q.sample(); err != nil {
		out.Why = "because of a value it can't read: " + err.Error()
		return out
	}
	for _, s := range q.asked() {
		found, err := q.otherThan(ctx, s, said)
		switch {
		case err != nil:
			out.Undecided++
			if out.Why == "" {
				out.Why = fmt.Sprintf("for %s: %v", q.function.shown(s.input), err)
			}
		case found != nil:
			out.Input, out.Gives, out.Accepts = found.Input, found.Gives, found.Accepts
			return out
		default:
			out.OnlyThis++
		}
		if out.Undecided == mostUndecided || ctx.Err() != nil {
			break
		}
	}
	if out.OnlyThis == 0 && out.Why == "" {
		out.Why = "because the function wasn't run with an input to ask about"
	}
	return out
}

func (q *inquiry) outputs() (said, unsaid []string) {
	var names []string
	for _, r := range q.ensures {
		names = append(names, q.function.resultsIn(r.term)...)
	}
	sort := func(name string, aliases []string) {
		if slices.ContainsFunc(names, func(n string) bool { return n == name || slices.Contains(aliases, n) }) {
			said = append(said, name)
		} else {
			unsaid = append(unsaid, name)
		}
	}
	for _, v := range q.function.Results {
		if !v.Unnamed && !slices.ContainsFunc(q.function.lists(), func(l List) bool { return l.has(v.Name) }) {
			sort(v.Name, v.Aliases)
		}
	}
	for _, l := range q.function.Returned {
		if !l.Unnamed {
			sort(l.Name, l.Aliases)
		}
	}
	return said, unsaid
}

func (q *inquiry) asked() []sample {
	type candidate struct {
		sample
		length int
	}
	var all []candidate
	seen := map[string]bool{}
	for _, s := range q.samples {
		if allowed, err := allHold(q.requires, s.given); s.outcome.Panic != "" || err != nil || !allowed {
			continue
		}
		if shown := toldInputs(q.function.shownGiven(s.input)); !seen[shown] {
			seen[shown] = true
			all = append(all, candidate{s, len(shown)})
		}
	}
	slices.SortStableFunc(all, func(a, b candidate) int { return a.length - b.length })
	count := min(len(all), mostAsked)
	out := make([]sample, count)
	for i := range out {
		out[i] = all[i*len(all)/count].sample
	}
	return out
}

func (q *inquiry) otherThan(ctx context.Context, s sample, said []string) (*Another, error) {
	entry, err := q.unlike(s, said)
	if err != nil {
		return nil, err
	}
	of := q.freed(entry)
	c, found, err := of.acceptedLike(ctx, q.ensures, lengthsIn(q.function.Given, s.given), lengthsIn(q.function.Returned, s.after))
	if err != nil || !found {
		return nil, err
	}
	if s, err = q.runAt(ctx, c); err != nil {
		return nil, err
	}
	names, err := of.function.givenAmounts(c)
	if err != nil {
		return nil, err
	}
	accepts, err := q.function.shownWrong(of.function, c)
	if err != nil {
		return nil, err
	}
	accepts = slices.DeleteFunc(accepts, func(in Input) bool {
		return !slices.Contains(said, in.Name) || told{in.Name, names[in.Name]}.same() == told{in.Name, s.after[in.Name]}.same()
	})
	if len(accepts) == 0 {
		return nil, errors.New("Z3 found a result they accept, but not for an input Proctor can show")
	}
	return &Another{Input: q.function.shownGiven(s.input), Gives: q.function.toldResults(s.input, s.outcome), Accepts: accepts}, nil
}

func lengthsIn(lists []List, names map[string]amount) map[string]int64 {
	out := map[string]int64{}
	for _, l := range lists {
		if v, known := names[l.Name]; known {
			out[l.Length] = v.list.length
		}
	}
	return out
}

func (q *inquiry) acceptedLike(ctx context.Context, ensures []rule, given, returned map[string]int64) (Case, bool, error) {
	fixed, all := q.lengths(nil), q.lengths(nil)
	var alike shape
	differs := Truth(false)
	for _, l := range q.function.slots() {
		n, known := given[l.Length]
		if known {
			fixed[l.Length] = numberOf(n)
		} else if n, known = returned[l.Length]; !known {
			return q.accepted(ctx, ensures)
		} else {
			differs = Either(differs, Not(Apply(OpEq, Bool, number64(l.Length), numberOf(n))))
		}
		all[l.Length] = numberOf(n)
		alike = append(alike, n)
	}
	a, err := q.withLengths(ctx, ensures, all, nil)
	if err != nil {
		return Case{}, false, err
	}
	if !a.none() {
		c, found, err := q.example(ctx, alike, -1, wanting(ensures, nil))
		return q.shownAccepted(ensures, a, c, found, err)
	}
	if isZero(differs) {
		return Case{}, false, nil
	}
	if a, err = q.withLengths(ctx, ensures, fixed, &differs); err != nil || a.none() {
		return Case{}, false, err
	}
	c, found, err := q.anywhere(ctx, -1, wanting(ensures, &differs))
	return q.shownAccepted(ensures, a, c, found, err)
}

func (q *inquiry) withLengths(ctx context.Context, ensures []rule, fixed map[string]Expr, more *Expr) (Answer, error) {
	v, err := q.view(nil, following{each: -1, fixed: fixed}, 0)
	if err != nil {
		return Answer{}, err
	}
	g, ok := wanting(ensures, more)(v)
	if !ok {
		return Answer{}, errors.New("the rules of ensures can't be asked about any result")
	}
	return v.find(ctx, g, false), nil
}

func (q *inquiry) unlike(s sample, said []string) (rule, error) {
	parts := []string{"true"}
	for _, v := range q.function.Params {
		if value, known := s.given[v.Name]; known {
			parts = append(parts, told{v.Name, value}.is())
		}
	}
	for _, l := range q.function.Given {
		if value, known := s.given[l.Name]; known {
			parts = append(parts, told{l.Name, value}.is())
		}
	}
	same := make([]string, len(said))
	for i, name := range said {
		same[i] = told{name, s.after[name]}.same()
	}
	text := strings.Join(parts, " && ") + " && !(" + strings.Join(same, " && ") + ")"
	rules, err := parseRules("another", []string{text}, q.reader)
	if err != nil {
		return rule{}, err
	}
	return rules[0], bindRules(rules, q.function.afterwards())
}

func (t told) is() string {
	if t.value.list == nil || t.value.list.text {
		return t.same()
	}
	if !t.value.truth {
		return t.name + " == nil"
	}
	return t.name + " != nil && " + t.same()
}

func (t told) same() string {
	v := t.value
	switch {
	case v.list != nil && !v.list.text:
		return v.list.same(t.name)
	case v.nilable && v.truth:
		return t.name + " != nil"
	case v.nilable:
		return t.name + " == nil"
	case v.list == nil && v.number == nil && v.truth:
		return t.name
	case v.list == nil && v.number == nil:
		return "!" + t.name
	}
	return t.name + " == " + v.String()
}

func (l *listed) same(name string) string {
	parts := []string{fmt.Sprintf("len(%s) == %d", name, l.length)}
	for i := range l.length {
		for k, f := range l.fields {
			parts = append(parts, told{fmt.Sprintf("%s[%d]%s", name, i, f.Name), l.at(k, i)}.same())
		}
	}
	return strings.Join(parts, " && ")
}
