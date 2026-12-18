package discover

import (
	"errors"
	"fmt"
	"strings"

	"proctor/internal/integrity"
	"proctor/internal/model"
	"proctor/internal/runner"
)

const (
	CatalogueChecked        = "checked"
	CatalogueCounterexample = "counterexample"
	CatalogueDrift          = "drift"

	CheckScenario  = "scenario"
	CheckTable     = "table"
	CheckCase      = "table_case"
	CheckInvariant = "invariant"

	catalogueNotReached = "the run stopped before the catalogue's checks ran"
	invariantUnchecked  = "no scenario of the catalogue ran, and the environment invariants are checked only around a scenario"
)

type CatalogueEntry struct {
	ID          string  `json:"id"`
	Requirement string  `json:"requirement"`
	Result      string  `json:"result"`
	Checks      []Check `json:"checks"`
}

type Check struct {
	ID            string     `json:"id"`
	Kind          string     `json:"kind,omitempty"`
	Specification string     `json:"specification,omitempty"`
	Status        string     `json:"status"`
	Case          string     `json:"case,omitempty"`
	Assertion     *Assertion `json:"assertion,omitempty"`
	Reason        string     `json:"reason,omitempty"`
}

func newCatalogue(entries []model.CatalogueEntry) []CatalogueEntry {
	if entries == nil {
		return nil
	}
	out := make([]CatalogueEntry, len(entries))
	for i, en := range entries {
		out[i] = CatalogueEntry{ID: en.ID, Requirement: en.Requirement, Result: CatalogueDrift, Checks: make([]Check, len(en.CheckedBy))}
		for j, ref := range en.CheckedBy {
			out[i].Checks[j] = Check{ID: ref, Status: rowNotRun, Reason: catalogueNotReached}
		}
	}
	return out
}

type catalogueIndex struct {
	scenarios map[string]string
	cases     map[string][]string
	invariant map[string]bool
}

func indexCatalogue(base *integrity.Report) catalogueIndex {
	ix := catalogueIndex{scenarios: map[string]string{}, cases: map[string][]string{}, invariant: map[string]bool{}}
	for _, sf := range base.Specs {
		for _, sc := range sf.Spec.Scenarios {
			ix.scenarios[sc.ID] = sf.Path
			if sc.Case != nil {
				ix.cases[sc.Case.Table] = append(ix.cases[sc.Case.Table], sc.ID)
			}
		}
	}
	for _, st := range base.Config.Invariants {
		ix.invariant[st.ID] = true
	}
	return ix
}

func (ix catalogueIndex) classify(ref string) (kind string, ids []string) {
	if table, id, isCase := strings.Cut(ref, "/"); isCase {
		if _, ok := ix.scenarios[id]; ok && table != "" {
			return CheckCase, []string{id}
		}
		return "", nil
	}
	switch {
	case ix.cases[ref] != nil:
		return CheckTable, ix.cases[ref]
	case ix.scenarios[ref] != "":
		return CheckScenario, []string{ref}
	case ix.invariant[ref]:
		return CheckInvariant, nil
	}
	return "", nil
}

func (e *engine) catalogue(base *integrity.Report) {
	entries := e.out.Catalogue
	if len(entries) == 0 {
		return
	}
	ix := indexCatalogue(base)
	want := map[string]bool{}
	for i := range entries {
		for j := range entries[i].Checks {
			ch := &entries[i].Checks[j]
			kind, ids := ix.classify(ch.ID)
			ch.Kind = kind
			for _, id := range ids {
				want[id] = true
				ch.Specification = ix.scenarios[id]
			}
		}
	}
	res, inv := e.runCatalogue(base, want)
	count := map[string]int{}
	for i := range entries {
		en := &entries[i]
		for j := range en.Checks {
			e.judgeCheck(&en.Checks[j], ix, res, inv)
		}
		en.Result = entryResult(en.Checks)
		count[en.Result]++
	}
	e.note("catalogue: %d requirement(s): %d checked, %d counterexample, %d drift", len(entries), count[CatalogueChecked], count[CatalogueCounterexample], count[CatalogueDrift])
}

type invariantSeen struct {
	checked bool
	steps   map[string]runner.StepResult
}

func (e *engine) runCatalogue(base *integrity.Report, want map[string]bool) (map[string]rowResult, invariantSeen) {
	res := map[string]rowResult{}
	inv := invariantSeen{steps: map[string]runner.StepResult{}}
	if len(want) == 0 {
		return res, inv
	}
	fill := func(r rowResult) {
		for id := range want {
			res[id] = r
		}
	}
	if e.stop != "" || e.wall.Err() != nil {
		fill(rowResult{status: rowNotRun, reason: e.notRunReason()})
		return res, inv
	}
	var specs []runner.SpecFile
	for _, sf := range base.Specs {
		cp := *sf.Spec
		cp.Scenarios = nil
		for _, sc := range sf.Spec.Scenarios {
			if want[sc.ID] {
				cp.Scenarios = append(cp.Scenarios, sc)
			}
		}
		if len(cp.Scenarios) > 0 {
			specs = append(specs, runner.SpecFile{Path: sf.Path, Spec: &cp})
		}
	}
	run, err := e.p.Run(e.wall, e.dir, e.env, base, specs)
	if err != nil {
		if se, ok := errors.AsType[*runner.SetupError](err); ok && (se.ExitCode == runner.ExitInvalid || se.ExitCode == runner.ExitIntegrity) {
			fill(rowResult{status: rowDiscarded, reason: "refused by the drivers' checks: " + strings.Join(se.Msgs, "; ")})
			return res, inv
		}
		e.stop = "the catalogue's checks couldn't run: " + err.Error()
		fill(rowResult{status: rowNotRun, reason: e.stop})
		return res, inv
	}
	seen := func(steps []runner.StepResult) {
		for _, st := range steps {
			if _, ok := inv.steps[st.ID]; !ok {
				inv.steps[st.ID] = st
			}
		}
	}
	seen(run.DirtyStart)
	for _, sc := range run.Scenarios {
		if !want[sc.ID] {
			continue
		}
		res[sc.ID] = e.judge(sc)
		seen(sc.LeftStateBehind)
		seen(sc.InvariantErrors)
		if sc.Result != runner.NotRun {
			inv.checked = true
		}
	}
	for id := range want {
		if _, ok := res[id]; !ok {
			res[id] = rowResult{status: rowDiscarded, reason: "the run reported no result for it"}
		}
	}
	return res, inv
}

func (e *engine) judgeCheck(ch *Check, ix catalogueIndex, res map[string]rowResult, inv invariantSeen) {
	ch.Status, ch.Reason = rowNotRun, ""
	switch ch.Kind {
	case CheckScenario:
		ch.set(res[ch.ID])
	case CheckCase:
		_, id, _ := strings.Cut(ch.ID, "/")
		ch.set(res[id])
	case CheckTable:
		e.judgeTable(ch, ix.cases[ch.ID], res)
	case CheckInvariant:
		judgeInvariant(ch, inv, e.describe)
	default:
		ch.Reason = "the copy of the working tree has no scenario, table, table case or invariant with this id"
	}
}

func (ch *Check) set(r rowResult) {
	ch.Status, ch.Reason = r.status, r.reason
	if r.status == rowFailed {
		sig := r.sig
		ch.Assertion = &sig
	}
}

func (e *engine) judgeTable(ch *Check, cases []string, res map[string]rowResult) {
	var other *rowResult
	otherCase := ""
	for _, id := range cases {
		r := res[id]
		switch r.status {
		case rowFailed:
			ch.set(r)
			ch.Case = id
			return
		case rowPassed:
		default:
			if other == nil {
				other, otherCase = &r, id
			}
		}
	}
	if other == nil {
		ch.Status = rowPassed
		return
	}
	ch.Status, ch.Reason = other.status, "case "+otherCase+": "+other.reason
}

func judgeInvariant(ch *Check, inv invariantSeen, describe func(runner.Assertion) string) {
	st, ok := inv.steps[ch.ID]
	switch {
	case ok && st.Result == runner.Fail:
		ch.Status = rowFailed
		for _, a := range st.Assertions {
			if a.Result != runner.Fail {
				continue
			}
			ch.Assertion = &Assertion{Step: st.ID, Kind: a.Kind, Target: a.Target, Message: describe(a)}
			return
		}
		ch.Status, ch.Reason = rowDiscarded, strings.TrimSpace("it failed without a failing assertion: "+st.Reason+" "+st.Message)
	case ok:
		ch.Status, ch.Reason = rowDiscarded, strings.TrimSpace(string(st.Result)+" "+st.Reason+": "+st.Message)
	case inv.checked:
		ch.Status = rowPassed
	default:
		ch.Reason = invariantUnchecked
	}
}

func entryResult(checks []Check) string {
	ran := false
	for _, ch := range checks {
		switch ch.Status {
		case rowFailed:
			return CatalogueCounterexample
		case rowPassed:
			ran = true
		}
	}
	if ran {
		return CatalogueChecked
	}
	return CatalogueDrift
}

func (o *Outcome) finishCatalogue(cases bool) {
	if o.Catalogue == nil {
		return
	}
	var checked, failed, drift int
	for _, en := range o.Catalogue {
		switch en.Result {
		case CatalogueChecked:
			checked++
		case CatalogueCounterexample:
			failed++
		default:
			drift++
			o.Inconclusive = append(o.Inconclusive, fmt.Sprintf("catalogue %s: none of its checks ran to a pass or a failure, so nothing checked the requirement in this run", en.ID))
		}
	}
	line := fmt.Sprintf("ran the checks of %d catalogue requirement(s): %d checked, %d counterexample, %d drift", len(o.Catalogue), checked, failed, drift)
	if cases {
		o.Summary += "; " + line
	} else {
		o.Summary = line
	}
	switch {
	case failed > 0 || len(o.Counterexamples) > 0:
		o.ExitCode = 1
	case len(o.Inconclusive) > 0:
		o.ExitCode = 2
	}
}
