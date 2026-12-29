package proof

import (
	"errors"
	"fmt"
	"slices"
	"strings"
)

const (
	NoOverflow = "noOverflow"
	overflows  = NoOverflow + "(): "
)

func isOverflow(what string) bool { return strings.HasPrefix(what, overflows) }

func (d doubt) isPanic() bool { return d.rule == nil && !isOverflow(d.panics) }

func readNoOverflow(ensures []rule, f Function) (asked bool, err error) {
	for i := range ensures {
		r := &ensures[i]
		if r.term.Op != NoOverflow {
			continue
		}
		if f.By != "" {
			return false, r.refusal(errors.New("it works only for a function in Go, since the program that translates another language doesn't say which numbers wrap"))
		}
		r.term, r.overflow, asked = Term{Name: "true", Text: r.term.Text, Column: r.term.Column}, true, true
	}
	return asked, nil
}

func (f Function) withOverflows(asked bool) (Function, error) {
	steps, err := rewritten(f.Steps, func(s Step) ([]Step, error) {
		switch {
		case s.Kind == StepWraps && asked:
			return []Step{{Kind: StepBranch, Place: s.Place, Condition: s.Condition, Then: []Step{{Kind: StepPanic, Place: s.Place, What: overflows + s.What}}}}, nil
		case s.Kind == StepWraps:
			return nil, nil
		case s.Kind == StepWatchBranch && asked:
			watched, stops := split(s.Then, func(s Step) bool { return s.Kind.Watches() })
			s.Then = watched
			if len(stops) == 0 {
				return []Step{s}, nil
			}
			place := s.Place
			place.Site = 0
			return []Step{s, {Kind: StepBranch, Place: place, Condition: s.Condition, Then: stops}}, nil
		}
		return []Step{s}, nil
	})
	if err != nil {
		return Function{}, err
	}
	f.Steps = steps
	return f, nil
}

func split(steps []Step, is func(Step) bool) (met, others []Step) {
	for _, s := range steps {
		if is(s) {
			met = append(met, s)
		} else {
			others = append(others, s)
		}
	}
	return met, others
}

func (q *inquiry) overflowsFirst(cases []Case, outcomes []Outcome) error {
	if !slices.ContainsFunc(q.ensures, func(r rule) bool { return r.overflow }) {
		return nil
	}
	for i, c := range cases {
		own, err := q.function.follow(q.stopped, c, mostRun, leastPick)
		switch {
		case errors.Is(err, errTooLong):
		case err != nil:
			return q.forInput(c, err)
		case isOverflow(own.Panic):
			outcomes[i] = own.Outcome
		}
	}
	return nil
}

func (x panicPoint) wanted() (that, otherwise string) {
	if isOverflow(x.what) {
		return fmt.Sprintf("that %s() holds (%s, at %s)", NoOverflow, strings.TrimPrefix(x.what, overflows), x.place), "it may not"
	}
	return fmt.Sprintf("that it doesn't panic (%s, at %s)", panicText(x.what, x.or), x.place), "it may panic"
}
