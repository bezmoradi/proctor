package discover

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/bezmoradi/proctor/protocol/plural"
	"proctor/internal/model"
	"proctor/internal/runner"
)

const maxImplicationProblems = 5

type implications struct {
	list       []model.Implication
	rep        map[string]*Implication
	first, all *sightings[impliedFailure]
	ran        map[string]bool
	unjudged   []unjudgedScenario
}

type unjudgedScenario struct {
	id, table, reason string
}

type impliedFailure struct {
	ce    ImplicationCounterexample
	fails []Failure
}

func newImplications(list []model.Implication) *implications {
	if len(list) == 0 {
		return nil
	}
	im := &implications{list: list, rep: map[string]*Implication{}, ran: map[string]bool{}, first: newImpliedFailures(), all: newImpliedFailures()}
	for _, l := range list {
		im.rep[l.ID] = &Implication{ID: l.ID, On: l.On}
	}
	return im
}

func newImpliedFailures() *sightings[impliedFailure] {
	return &sightings[impliedFailure]{simpler: func(a, b impliedFailure) bool { return false }}
}

func (im *implications) collect(out *runner.Outcome, rows map[string]*row, e *engine) {
	for _, sc := range out.Scenarios {
		if rows[sc.ID] == nil && !im.ran[sc.ID] {
			im.noteUnjudged(sc, e.judge(sc))
		}
		if sc.Result == runner.NotRun || sc.DirtySince != "" || im.ran[sc.ID] {
			continue
		}
		im.ran[sc.ID] = true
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
				var fails []Failure
				for _, a := range got.Assertions {
					if a.Result != runner.Pass {
						fails = append(fails, Failure{Assertion: assertionOf(st.ID, a, e.p.Describe)})
					}
				}
				if len(fails) == 0 {
					r.Held++
					continue
				}
				r.Failed++
				ce := ImplicationCounterexample{Implication: got.ID, On: r.On, Scenario: sc.ID, Table: sc.Table, Step: st.ID}
				if rw := rows[sc.ID]; rw != nil {
					row := rw.report()
					ce.Row = &row
				}
				im.add(ce, fails)
			}
		}
	}
}

func (im *implications) noteUnjudged(sc runner.ScenarioResult, r rowResult) {
	if r.status == rowDiscarded && !slices.ContainsFunc(im.unjudged, func(u unjudgedScenario) bool { return u.id == sc.ID }) {
		im.unjudged = append(im.unjudged, unjudgedScenario{id: sc.ID, table: sc.Table, reason: r.reason})
	}
}

func (im *implications) unjudgedProblem(on string) string {
	n, first := 0, unjudgedScenario{}
	for _, u := range im.unjudged {
		if u.id == on || u.table == on {
			if n == 0 {
				first = u
			}
			n++
		}
	}
	if n == 0 {
		return ""
	}
	return fmt.Sprintf("%s of %s gave neither a pass nor a failure, so facts may be missing; the first, %s: %s; run proctor run --only %s to see why", plural.Count(n, "run"), on, first.id, first.reason, first.id)
}

func (im *implications) add(ce ImplicationCounterexample, fails []Failure) {
	for i, f := range fails {
		ce.Assertion = f.Assertion
		if i == 0 {
			im.first.add(ce.Implication, f.key(), ce.Scenario, "", impliedFailure{ce: ce, fails: fails})
		}
		im.all.add(ce.Implication, f.key(), ce.Scenario, "", impliedFailure{ce: ce, fails: fails})
	}
}

func (im *implications) counterexamples() []ImplicationCounterexample {
	var out []ImplicationCounterexample
	add := func(s *sighting[impliedFailure]) {
		ce := s.best.ce
		ce.Others = besides(s.best.fails, Failure{Assertion: ce.Assertion}, nil).Others
		for _, id := range im.all.also(s.in, s.key, ce.Scenario) {
			if !slices.Contains(ce.Also, id) {
				ce.Also = append(ce.Also, id)
			}
		}
		out = append(out, ce)
	}
	for _, s := range im.first.list {
		add(s)
	}
	covered := func(in, key string) bool {
		return slices.ContainsFunc(out, func(ce ImplicationCounterexample) bool {
			listed := func(f Failure) bool { return f.key() == key }
			return ce.Implication == in && (listed(Failure{Assertion: ce.Assertion}) || slices.ContainsFunc(ce.Others, listed))
		})
	}
	for s := im.all.uncovered(covered); s != nil; s = im.all.uncovered(covered) {
		add(s)
	}
	return out
}

func (im *implications) report(o *Outcome) {
	for _, l := range im.list {
		r := *im.rep[l.ID]
		r.Status = ImplicationExercised
		if r.Applied == 0 {
			r.Status = ImplicationUnexercised
		}
		if p := im.unjudgedProblem(l.On); p != "" {
			r.Problems = append(r.Problems, p)
		}
		o.Implications = append(o.Implications, r)
	}
	o.ImplicationCounterexamples = im.counterexamples()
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
		if e.haltReason(ctx) != "" {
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
			e.cantRun("the scenarios implications are checked on couldn't run", err)
			return
		}
		e.note("implications: ran %s of %s: %s", plural.Count(len(scs), "scenario"), p, strings.Join(ids, ", "))
	}
}
