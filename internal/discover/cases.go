package discover

import (
	"context"
	"fmt"
	"slices"

	"github.com/bezmoradi/proctor/protocol/plural"
	"proctor/internal/model"
)

type failedRow struct {
	fam *family
	row *row
	res rowResult
	sig Failure
}

type found struct {
	failedRow
	at int
}

type caseSearch struct {
	first, all *sightings[failedRow]
	found      []*found
}

func newCaseSearch() *caseSearch {
	simpler := func(a, b failedRow) bool { return a.fam.simpler(a.row, b.row) }
	keyOf := func(r failedRow) string { return r.sig.key() }
	return &caseSearch{first: &sightings[failedRow]{simpler: simpler, keyOf: keyOf}, all: &sightings[failedRow]{simpler: simpler, keyOf: keyOf}}
}

func (cs *caseSearch) rekey() {
	cs.first.rekey()
	cs.all.rekey()
}

func (cs *caseSearch) note(f *family, rw *row, r rowResult, from string) {
	if r.status != rowFailed {
		return
	}
	r.saw = nil
	if from == "" {
		cs.first.add(f.cfg.Table, r.fails[0].key(), rw.id, from, failedRow{fam: f, row: rw, res: r, sig: r.fails[0]})
	}
	for _, fl := range r.fails {
		if fl.ownFailure() {
			cs.all.add(f.cfg.Table, fl.key(), rw.id, from, failedRow{fam: f, row: rw, res: r, sig: fl})
		}
	}
}

func (e *engine) findCases(ctx context.Context, cs *caseSearch) {
	collecting := e.imp
	e.imp = nil
	defer func() { e.imp = collecting }()
	cs.rekey()
	e.settleRows(cs)
	for _, s := range cs.first.list {
		e.addCase(cs, s)
	}
	for i := 0; ; i++ {
		if i == len(cs.found) {
			s := cs.all.uncovered(func(in, key string) bool { return e.caseCovered(cs, in, key) })
			if s == nil {
				return
			}
			e.addCase(cs, s)
		}
		e.shrinkOne(ctx, cs, cs.found[i])
	}
}

func (e *engine) settleRows(cs *caseSearch) {
	tried := map[string]bool{}
	for *e.p.Campaign.Budget.Shrink > 0 && e.haltReason(e.wall) == "" {
		i := slices.IndexFunc(cs.first.list, func(s *sighting[failedRow]) bool {
			return !tried[s.best.row.id] && slices.ContainsFunc(cs.first.list, func(o *sighting[failedRow]) bool {
				_, shared := e.shapes.common(s.best.sig.Assertion, o.best.sig.Assertion)
				return o != s && o.in == s.in && shared > 0
			})
		})
		if i < 0 {
			return
		}
		b := cs.first.list[i].best
		tried[b.row.id] = true
		cs.learn(e, b.res.fails, e.runRows(e.wall, b.fam.ref, []*row{b.row})[b.row.id].fails)
	}
}

func (cs *caseSearch) learn(e *engine, before, after []Failure) {
	e.shapes.learn(assertionsOf(before), assertionsOf(after))
	cs.rekey()
}

func (e *engine) caseCovered(cs *caseSearch, in, key string) bool {
	return slices.ContainsFunc(cs.found, func(fd *found) bool {
		if fd.fam.cfg.Table != in {
			return false
		}
		listed := func(f Failure) bool { return f.ownFailure() && f.key() == key }
		return fd.sig.key() == key || slices.ContainsFunc(e.out.Counterexamples[fd.at].Others, listed)
	})
}

func (e *engine) addCase(cs *caseSearch, s *sighting[failedRow]) {
	b := s.best
	if s.from != "" || slices.ContainsFunc(cs.found, func(fd *found) bool { return fd.row.id == b.row.id }) {
		b.row = e.renamed(b.fam, b.row)
	}
	e.out.Counterexamples = append(e.out.Counterexamples, Counterexample{Table: b.fam.cfg.Table, Specification: b.fam.ref.spec, Seed: b.row.seed, Case: b.row.id,
		Assertion: b.sig.Assertion, Invariant: b.sig.Invariant, Original: b.row.report(), Shrunk: b.row.report(),
		Also: cs.all.also(s.in, s.key, b.row.id), FoundShrinking: s.from, FailedWith: besides(b.res.fails, b.sig, b.res.skipped)})
	cs.found = append(cs.found, &found{failedRow: b, at: len(e.out.Counterexamples) - 1})
	if s.from != "" {
		e.note("shrinking %s %s found another failure: %s", b.fam.cfg.Table, s.from, b.row.id)
	}
}

func (e *engine) renamed(f *family, rw *row) *row {
	e.nexts[rw.seed]++
	out, err := e.build(f, fmt.Sprintf("gen-%d-%d", rw.seed, e.nexts[rw.seed]), rw.seed, rw.vals)
	if err != nil {
		e.cantRun("a counterexample's row couldn't be written under a case id of its own", err)
		return rw
	}
	return out
}

func (e *engine) shrinkOne(ctx context.Context, cs *caseSearch, fd *found) {
	ce := &e.out.Counterexamples[fd.at]
	kept := map[string]rowResult{fd.row.key: fd.res}
	run := func(rw *row, before []Failure) (rowResult, bool) {
		r := e.runRows(e.wall, fd.fam.ref, []*row{rw})[rw.id]
		noted := r
		if before != nil {
			cs.learn(e, before, r.fails)
			if _, same := amongFailures(r.fails, fd.sig); !same && ce.FoundShrinking != "" {
				noted.fails = slices.DeleteFunc(slices.Clone(r.fails), func(f Failure) bool { return fd.sig.sameLevel(f.Assertion) })
			}
		}
		cs.note(fd.fam, rw, noted, ce.Case)
		_, same := amongFailures(r.fails, fd.sig)
		return r, same
	}
	budget := *e.p.Campaign.Budget.Shrink
	confirm := budget > 0 && ce.Invariant == ""
	confirmed := 0
	if confirm && e.haltReason(ctx) == "" {
		confirmed = 1
		if r, same := run(fd.row, fd.res.fails); !same && e.haltReason(ctx) == "" {
			ce.Shrink = Shrink{Result: ShrinkFlaky, Attempts: 1, Reason: "run again before shrinking, the row " + rowOutcome(r) + ", so it wasn't shrunk"}
			e.note("%s %s failed once and not again: flaky", ce.Table, ce.Case)
			return
		}
	}
	if confirm {
		budget = max(0, budget-1-model.ShrinkConfirmRuns)
	}
	cur, s := e.shrinkRow(ctx, fd.fam, fd.row, budget, func(cand *row) attempt {
		r, same := run(cand, nil)
		switch {
		case r.refused:
			return attempt{}
		case r.invariant:
			return attempt{counted: true, stop: r.reason}
		}
		keep := same && nothingNew(r.fails, fd.res.fails)
		if keep {
			kept[cand.key] = r
		}
		return attempt{counted: true, keep: keep}
	})
	s.Attempts += confirmed
	for range model.ShrinkConfirmRuns {
		if !confirm || cur == fd.row || s.Result == ShrinkStopped || s.Result == ShrinkFlaky || e.haltReason(ctx) != "" {
			break
		}
		s.Attempts++
		if r, same := run(cur, kept[cur.key].fails); !same && e.haltReason(ctx) == "" {
			s.Result, s.Reason = ShrinkFlaky, "run again after shrinking, the shrunk row "+rowOutcome(r)+", so the original row, which failed twice, is kept"
			cur = fd.row
		}
	}
	last := kept[cur.key]
	ce.Shrunk, ce.Shrink, ce.FailedWith = cur.report(), s, besides(last.fails, fd.sig, last.skipped)
	e.note("shrank %s %s: %s after %s", ce.Table, ce.Case, s.Result, plural.Count(s.Attempts, "run"))
}

func rowOutcome(r rowResult) string {
	switch r.status {
	case rowPassed:
		return "passed"
	case rowFailed:
		return "failed another assertion: " + r.fails[0].Message + othersText(r.fails[1:])
	}
	return "didn't run to a result: " + r.reason
}
