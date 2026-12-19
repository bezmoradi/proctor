package discover

import (
	"context"
	"errors"
	"slices"
	"strings"

	"proctor/internal/model"
	"proctor/internal/runner"
)

const maxImplicationProblems = 5

type implications struct {
	list  []model.Implication
	rep   map[string]*Implication
	found []ImplicationCounterexample
	ran   map[string]bool
}

func newImplications(list []model.Implication) *implications {
	if len(list) == 0 {
		return nil
	}
	im := &implications{list: list, rep: map[string]*Implication{}, ran: map[string]bool{}}
	for _, l := range list {
		im.rep[l.ID] = &Implication{ID: l.ID, On: l.On}
	}
	return im
}

func (im *implications) collect(out *runner.Outcome, rows map[string]*row, describe func(runner.Assertion) string) {
	for _, sc := range out.Scenarios {
		if sc.Result != runner.NotRun {
			im.ran[sc.ID] = true
		}
		for _, st := range sc.Steps {
			if st.Phase != runner.PhaseVerification {
				continue
			}
			for _, got := range st.Implied {
				r := im.rep[got.ID]
				if r == nil {
					continue
				}
				r.Facts++
				if got.Problem != "" {
					if len(r.Problems) < maxImplicationProblems && !slices.Contains(r.Problems, got.Problem) {
						r.Problems = append(r.Problems, got.Problem)
					}
					continue
				}
				if !got.Applies {
					continue
				}
				r.Applied++
				i := slices.IndexFunc(got.Assertions, func(a runner.Assertion) bool { return a.Result != runner.Pass })
				if i < 0 {
					r.Held++
					continue
				}
				r.Failed++
				a := got.Assertions[i]
				msg := a.Message
				if describe != nil {
					msg = describe(a)
				}
				im.add(ImplicationCounterexample{Implication: got.ID, On: r.On, Scenario: sc.ID, Table: sc.Table, Step: st.ID,
					Assertion: Assertion{Step: st.ID, Kind: a.Kind, Target: a.Target, Message: msg}}, rows[sc.ID])
			}
		}
	}
}

func (im *implications) add(ce ImplicationCounterexample, rw *row) {
	for i := range im.found {
		f := &im.found[i]
		if f.Implication == ce.Implication && f.Assertion.same(ce.Assertion) {
			if f.Scenario != ce.Scenario && !slices.Contains(f.Also, ce.Scenario) {
				f.Also = append(f.Also, ce.Scenario)
			}
			return
		}
	}
	if rw != nil {
		r := rw.report()
		ce.Row = &r
	}
	im.found = append(im.found, ce)
}

func (im *implications) report(o *Outcome) {
	for _, l := range im.list {
		r := *im.rep[l.ID]
		r.Status = ImplicationExercised
		if r.Applied == 0 {
			r.Status = ImplicationUnexercised
		}
		o.Implications = append(o.Implications, r)
	}
	o.ImplicationCounterexamples = im.found
}

func (e *engine) implicationRuns(ctx context.Context) {
	if e.imp == nil {
		return
	}
	byPath := map[string][]model.Scenario{}
	specOf := map[string]*model.Spec{}
	var paths []string
	for _, l := range e.imp.list {
		for _, ref := range e.scenarios {
			sc := ref.sc
			if sc.ID != l.On && (sc.Case == nil || sc.Case.Table != l.On) || e.imp.ran[sc.ID] {
				continue
			}
			if !slices.Contains(paths, ref.path) {
				paths = append(paths, ref.path)
				specOf[ref.path] = ref.spec
			}
			if !slices.ContainsFunc(byPath[ref.path], func(s model.Scenario) bool { return s.ID == sc.ID }) {
				byPath[ref.path] = append(byPath[ref.path], *sc)
			}
		}
	}
	slices.Sort(paths)
	for _, p := range paths {
		if e.stop != "" || ctx.Err() != nil || e.wall.Err() != nil {
			return
		}
		spec := specOf[p]
		order := map[string]int{}
		for i, sc := range spec.Scenarios {
			order[sc.ID] = i
		}
		scs := byPath[p]
		slices.SortFunc(scs, func(a, b model.Scenario) int { return order[a.ID] - order[b.ID] })
		cp := *spec
		cp.Scenarios = scs
		ids := make([]string, len(scs))
		for i, sc := range scs {
			ids[i] = sc.ID
		}
		_, err := e.run(e.wall, e.base, []runner.SpecFile{{Path: p, Spec: &cp}}, false, nil)
		if err != nil {
			if se, ok := errors.AsType[*runner.SetupError](err); ok {
				e.stop = "the scenarios implications are checked on couldn't run: " + strings.Join(se.Msgs, "; ")
			} else {
				e.stop = "the scenarios implications are checked on couldn't run: " + err.Error()
			}
			return
		}
		e.note("implications: ran %d scenario(s) of %s: %s", len(scs), p, strings.Join(ids, ", "))
	}
}
