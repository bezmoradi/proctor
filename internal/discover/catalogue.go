package discover

import (
	"fmt"
	"slices"
	"strings"

	"github.com/bezmoradi/proctor/protocol/plural"
	"proctor/internal/integrity"
	"proctor/internal/model"
	"proctor/internal/runner"
)

const (
	CatalogueChecked        = "checked"
	CatalogueCounterexample = "counterexample"
	CataloguePartlyChecked  = "partly_checked"
	CatalogueDrift          = "drift"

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
	Also          []Also     `json:"also_failed,omitempty"`
	Reason        string     `json:"reason,omitempty" said:"app"`
	FailedWith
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

func (e *engine) catalogue() {
	base := e.base
	entries := e.out.Catalogue
	if len(entries) == 0 {
		return
	}
	refs := base.CatalogueRefs()
	want, named := map[string]bool{}, map[string]bool{}
	cases := map[string][]string{}
	for i := range entries {
		for j := range entries[i].Checks {
			ch := &entries[i].Checks[j]
			kind, ids := refs.Classify(ch.ID)
			ch.Kind = kind
			cases[ch.ID] = ids
			for _, id := range ids {
				want[id] = true
				named[id] = named[id] || kind != integrity.RefTable
				ch.Specification = e.scenarios[id].path
			}
		}
	}
	res, inv := e.runCatalogue(base, want, named)
	count := map[string]int{}
	for i := range entries {
		en := &entries[i]
		for j := range en.Checks {
			e.judgeCheck(&en.Checks[j], cases[en.Checks[j].ID], res, inv)
		}
		en.Result = entryResult(en.Checks)
		count[en.Result]++
	}
	e.note("catalogue: %s: %d checked, %d counterexample, %d partly checked, %d drift", plural.Count(len(entries), "requirement"), count[CatalogueChecked], count[CatalogueCounterexample], count[CataloguePartlyChecked], count[CatalogueDrift])
}

type invariantSeen struct {
	checked   bool
	unchecked string
	steps     map[string]runner.StepResult
}

func (e *engine) runCatalogue(base *integrity.Report, want, named map[string]bool) (map[string]rowResult, invariantSeen) {
	res := map[string]rowResult{}
	inv := invariantSeen{steps: map[string]runner.StepResult{}}
	e.runChecks(base, want, named, res, &inv)
	return res, inv
}

type tableRun struct {
	spec  string
	table string
	rows  []*row
	log   logWindow
	named bool
}

func (e *engine) runChecks(base *integrity.Report, want, named map[string]bool, res map[string]rowResult, inv *invariantSeen) []*runner.AppLogResult {
	if len(want) == 0 {
		return nil
	}
	fill := func(r rowResult) {
		for id := range want {
			res[id] = r
		}
	}
	if why := e.haltReason(e.wall); why != "" {
		fill(rowResult{status: rowNotRun, reason: why})
		return nil
	}
	specs := runner.OnlyScenarios(runSpecs(base.Specs), want)
	if len(specs) == 0 {
		fill(rowResult{status: rowDiscarded, reason: "no listed specification has a scenario of the catalogue's checks"})
		return nil
	}
	run, err := e.run(e.wall, base, specs, false, nil)
	if err != nil {
		if reason, ok := refusedByDrivers(err); ok {
			fill(rowResult{status: rowDiscarded, reason: reason})
			return nil
		}
		fill(rowResult{status: rowNotRun, reason: e.cantRun("the catalogue's checks couldn't run", err)})
		return nil
	}
	seen := func(steps []runner.StepResult) {
		for _, st := range steps {
			if _, ok := inv.steps[st.ID]; !ok {
				inv.steps[st.ID] = st
			}
		}
	}
	seen(run.DirtyStart)
	var tables []*tableRun
	for _, sc := range run.Scenarios {
		if !want[sc.ID] {
			continue
		}
		res[sc.ID] = e.judge(run, sc).withoutCatch()
		seen(sc.FailedInvariants)
		if sc.Table != "" {
			at := slices.IndexFunc(tables, func(t *tableRun) bool { return t.spec == sc.Spec && t.table == sc.Table })
			if at < 0 {
				at = len(tables)
				tables = append(tables, &tableRun{spec: sc.Spec, table: sc.Table, log: e.windowOf(run, sc)})
			}
			tables[at].rows = append(tables[at].rows, &row{id: sc.ID})
			tables[at].named = tables[at].named || named[sc.ID]
		}
		switch {
		case sc.InvariantsRan:
			inv.checked = true
		case sc.Result != runner.NotRun && inv.unchecked == "":
			inv.unchecked = sc.ID
		}
	}
	for id := range want {
		if _, ok := res[id]; !ok {
			res[id] = rowResult{status: rowDiscarded, reason: "the run reported no result for it"}
		}
	}
	var logs []*runner.AppLogResult
	for _, t := range tables {
		switch {
		case t.named && len(t.rows) > 1 && t.log.shared && (t.log.blamesRow() || t.log.unread()):
			logs = append(logs, e.judgeApart(t.table, t.rows, t.log, res, func() []*runner.AppLogResult { return e.runHalves(base, t.rows, res, inv) })...)
		case t.log.al != nil:
			logs = append(logs, t.log.al)
		}
	}
	return logs
}

func (e *engine) runHalves(base *integrity.Report, rows []*row, res map[string]rowResult, inv *invariantSeen) []*runner.AppLogResult {
	h := len(rows) / 2
	var found []*runner.AppLogResult
	for _, half := range [][]*row{rows[:h], rows[h:]} {
		ids := map[string]bool{}
		for _, rw := range half {
			ids[rw.id] = true
		}
		found = append(found, e.runChecks(base, ids, ids, res, inv)...)
	}
	return found
}

func (e *engine) judgeCheck(ch *Check, ids []string, res map[string]rowResult, inv invariantSeen) {
	ch.Status, ch.Reason = rowNotRun, ""
	switch ch.Kind {
	case integrity.RefScenario, integrity.RefTableCase:
		ch.set(res[ids[0]])
	case integrity.RefTable:
		e.judgeTable(ch, ids, res)
	case integrity.RefInvariant:
		judgeInvariant(ch, inv, e.p.Describe)
	default:
		ch.Reason = "the copy of the working tree has no scenario, table, table case or invariant with this id"
	}
}

func (ch *Check) set(r rowResult) {
	ch.Status, ch.Reason = r.status, r.reason
	if r.status == rowFailed {
		ch.Assertion, ch.FailedWith = &r.fails[0].Assertion, besides(r.fails, r.fails[0], r.skipped)
	}
}

func (e *engine) judgeTable(ch *Check, cases []string, res map[string]rowResult) {
	if len(cases) == 0 {
		ch.Reason = "the table has no case in the copy of the working tree"
		return
	}
	var other *rowResult
	otherCase := ""
	listed := map[string]bool{}
	for _, id := range cases {
		r := res[id]
		switch r.status {
		case rowFailed:
			if ch.Case == "" {
				ch.set(r)
				ch.Case = id
			} else {
				ch.Also = append(ch.Also, Also{Case: id, Message: r.fails[0].Where() + ": " + r.fails[0].Label() + ": " + r.fails[0].Message})
				for _, f := range r.fails {
					if f.ownFailure() && !listed[f.key()] {
						f.Case = id
						ch.Others = append(ch.Others, f)
					}
				}
			}
			for _, f := range r.fails {
				if f.ownFailure() {
					listed[f.key()] = true
				}
			}
		case rowPassed:
		default:
			if other == nil {
				other, otherCase = &r, id
			}
		}
	}
	var logs []Failure
	for _, id := range cases {
		for _, f := range res[id].logs {
			if !listed[f.key()] {
				listed[f.key()] = true
				logs = append(logs, f)
			}
		}
	}
	switch {
	case ch.Case != "":
		ch.Others = append(ch.Others, logs...)
		return
	case other != nil && other.onLog:
		ch.set(rowResult{status: rowFailed, fails: logs})
		return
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
		var fails []Failure
		for _, a := range st.Assertions {
			if a.Result == runner.Fail {
				fails = append(fails, Failure{Invariant: st.ID, Assertion: assertionOf(st.ID, a, describe)})
			}
		}
		if len(fails) > 0 {
			ch.Assertion, ch.FailedWith = &fails[0].Assertion, besides(fails, fails[0], nil)
			return
		}
		ch.Status, ch.Reason = rowDiscarded, strings.TrimSpace("it failed without a failing assertion: "+st.Reason+" "+st.Message)
	case ok:
		ch.Status, ch.Reason = rowDiscarded, strings.TrimSpace(string(st.Result)+" "+st.Reason+": "+st.Message)
	case inv.unchecked != "":
		ch.Reason = "the run ended before the environment invariants were checked after " + inv.unchecked + ", so what it left behind is unknown"
	case inv.checked:
		ch.Status = rowPassed
	default:
		ch.Reason = invariantUnchecked
	}
}

func entryResult(checks []Check) string {
	passed := 0
	for _, ch := range checks {
		switch ch.Status {
		case rowFailed:
			return CatalogueCounterexample
		case rowPassed:
			passed++
		}
	}
	switch passed {
	case 0:
		return CatalogueDrift
	case len(checks):
		return CatalogueChecked
	}
	return CataloguePartlyChecked
}

func (en CatalogueEntry) unfinished() string {
	var out []string
	for _, ch := range en.Checks {
		if ch.Status != rowPassed {
			out = append(out, fmt.Sprintf("%s %s: %s", ch.ID, strings.ReplaceAll(ch.Status, "_", " "), ch.Reason))
		}
	}
	return strings.Join(out, "; ")
}

func (o *Outcome) catalogueResult() keyResult {
	if o.Catalogue == nil {
		return keyResult{}
	}
	var k keyResult
	var checked, partly, drift int
	for _, en := range o.Catalogue {
		switch en.Result {
		case CatalogueChecked:
			checked++
		case CatalogueCounterexample:
			k.found++
		case CataloguePartlyChecked:
			partly++
			k.inconclusive = append(k.inconclusive, fmt.Sprintf("catalogue %s: not every check it names ran to a pass, so the requirement was checked only in part: %s", en.ID, en.unfinished()))
		default:
			drift++
			k.inconclusive = append(k.inconclusive, fmt.Sprintf("catalogue %s: none of its checks ran to a pass or a failure, so nothing checked the requirement in this run: %s", en.ID, en.unfinished()))
		}
	}
	k.summary = fmt.Sprintf("ran the checks of %s: %d checked, %d counterexample, %d partly checked, %d drift", plural.Count(len(o.Catalogue), "catalogue requirement"), checked, k.found, partly, drift)
	return k
}
