package discover

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/bezmoradi/proctor/protocol/plural"
	"proctor/internal/expr"
	"proctor/internal/integrity"
	"proctor/internal/lifecycle"
	"proctor/internal/model"
	"proctor/internal/runner"
	"proctor/internal/workcopy"
)

const (
	referenceLabel     = copyLabel + "-reference"
	promotedDiffPrefix = "differential-"
)

type Reference struct {
	Copy workcopy.Env
	Run  RunFunc
}

type DifferentialOutcome struct {
	Reference       []string         `json:"reference"`
	Compare         []string         `json:"compare"`
	Logs            string           `json:"logs,omitempty"`
	Up              *workcopy.Script `json:"up,omitempty"`
	Down            *workcopy.Script `json:"down,omitempty"`
	LeftRunning     []string         `json:"left_running,omitempty"`
	Tables          []DiffTable      `json:"tables"`
	Counterexamples []Difference     `json:"counterexamples"`
}

type DiffTable struct {
	Table         string     `json:"table"`
	Specification string     `json:"specification"`
	Cases         int        `json:"cases"`
	Compared      int        `json:"compared"`
	Differing     int        `json:"differing"`
	Discarded     int        `json:"discarded"`
	Unjudged      int        `json:"unjudged"`
	NotRun        int        `json:"not_run"`
	MaxDiscard    *float64   `json:"max_discard,omitempty"`
	Discards      []Discard  `json:"discards,omitempty"`
	UnjudgedCases []Unjudged `json:"unjudged_cases,omitempty"`
}

type FactAt struct {
	Found bool   `json:"found"`
	Value string `json:"value,omitempty" said:"app"`
}

type Difference struct {
	Table         string `json:"table"`
	Specification string `json:"specification"`
	Seed          int64  `json:"seed,omitempty"`
	Case          string `json:"case"`
	Step          string `json:"step"`
	Path          string `json:"path"`
	Application   FactAt `json:"application"`
	Reference     FactAt `json:"reference"`
	OriginalSaid  string `json:"original_message,omitempty" said:"app"`
	Original      Row    `json:"original"`
	Shrunk        Row    `json:"shrunk"`
	Shrink        Shrink `json:"shrink"`
	Also          []Also `json:"also_differed,omitempty"`

	Others         []DifferenceAt `json:"other_differences,omitempty"`
	FoundShrinking string         `json:"found_while_shrinking,omitempty"`
}

type DifferenceAt struct {
	Step        string `json:"step"`
	Path        string `json:"path"`
	Application FactAt `json:"application"`
	Reference   FactAt `json:"reference"`
}

func (d DifferenceAt) Message() string {
	return "application " + d.Application.shown() + ", reference " + d.Reference.shown()
}

func (f FactAt) shown() string {
	if !f.Found {
		return "(nothing there)"
	}
	return f.Value
}

func (d DifferenceAt) key() string { return d.Step + "\x00" + d.Path }

type side struct {
	dir string
	env map[string]string
	run RunFunc
}

type ranRows struct {
	fam  *family
	rows []*row
}

type compared struct {
	status  string
	reason  string
	refused bool
	diffs   []DifferenceAt
	steps   []string
	skipped []string
}

func (c compared) differsAt(at DifferenceAt) (DifferenceAt, bool) {
	i := slices.IndexFunc(c.diffs, func(d DifferenceAt) bool { return d.key() == at.key() })
	if i < 0 {
		return DifferenceAt{}, false
	}
	return c.diffs[i], true
}

func (c compared) nothingNew(original compared) bool {
	return !slices.ContainsFunc(c.diffs, func(d DifferenceAt) bool {
		_, before := original.differsAt(d)
		return !before
	})
}

func (c compared) besides(at DifferenceAt) []DifferenceAt {
	return slices.DeleteFunc(slices.Clone(c.diffs), func(d DifferenceAt) bool { return d.key() == at.key() })
}

const (
	diffSame    = "same"
	diffDiffers = "differs"
)

func (e *engine) keepRan(f *family, batch []*row, res map[string]rowResult) {
	d := e.p.Campaign.Differential
	if d == nil || !slices.Contains(d.Cases, f.cfg.Table) {
		return
	}
	var rr *ranRows
	for _, r := range e.ran {
		if r.fam == f {
			rr = r
		}
	}
	if rr == nil {
		rr = &ranRows{fam: f}
		e.ran = append(e.ran, rr)
	}
	for _, rw := range batch {
		if st := res[rw.id].status; st == rowPassed || st == rowFailed {
			rr.rows = append(rr.rows, rw)
		}
	}
}

func (e *engine) withReference(ctx context.Context, fn func()) {
	if !e.p.referenced() {
		fn()
		return
	}
	d := e.p.Campaign.Differential
	do := &DifferentialOutcome{Reference: slices.Sorted(maps.Keys(d.Reference.EnvironmentVar)), Compare: d.Compare, Logs: lifecycle.ShownPath(e.p.Reference.Copy.LogDir), Tables: []DiffTable{}, Counterexamples: []Difference{}}
	e.out.Differential = do
	cp := e.p.Reference.Copy.Start(ctx, e.src, referenceLabel, func(string) []string { return nil }, nil, func(ctx context.Context, dir string, env map[string]string) {
		e.reference = &side{dir: dir, env: env, run: e.p.Reference.Run}
		fn()
	})
	do.Up, do.Down, do.LeftRunning = cp.Up, cp.Down, cp.LeftRunning
	e.out.hidden = append(e.out.hidden, cp.Hidden...)
	e.out.Leftovers = append(e.out.Leftovers, cp.Leftovers...)
	var msgs []string
	if e.stop != "" {
		msgs = append(msgs, e.stop)
	}
	if cp.Problem != "" {
		msg := "the reference: " + cp.Problem
		if cp.Up != nil && !cp.Up.OK() {
			msg += "; see " + cp.Up.Log
		}
		msgs = append(msgs, msg)
	}
	if cp.Down != nil && !cp.Down.OK() {
		msgs = append(msgs, "the reference's down script "+cp.Down.Problem()+"; it may have left containers, processes or images behind; see "+cp.Down.Log)
	}
	e.stop = strings.Join(msgs, "; ")
}

func (e *engine) runDifferential(ctx context.Context) {
	d := e.p.Campaign.Differential
	do := e.out.Differential
	if d == nil || do == nil || e.reference == nil {
		return
	}
	fams := map[string]*family{}
	if all, err := e.families(); err != nil {
		e.stop = err.Error()
	} else {
		for _, f := range all {
			fams[f.cfg.Table] = f
		}
	}
	for _, table := range d.Cases {
		cf := fams[table]
		if cf == nil {
			if e.stop == "" {
				e.stop = "differential.cases names table " + table + ", which has no entry in cases"
			}
			continue
		}
		dt := DiffTable{Table: table, Specification: cf.ref.spec, MaxDiscard: cf.cfg.MaxDiscard}
		ds := newDiffSearch()
		var gen []*row
		for _, rr := range e.ran {
			if rr.fam.cfg.Table == table {
				gen = rr.rows
			}
		}
		dt.Cases = len(gen)
		for start := 0; start < len(gen); start += batchSize {
			batch := gen[start:min(start+batchSize, len(gen))]
			res := e.compareRows(e.wall, cf.ref, batch)
			for _, rw := range batch {
				ds.tally(&dt, cf, rw, res[rw.id])
			}
			e.note("differential table %s: %s compared", table, plural.Count(len(batch), "case"))
		}
		e.findDifferences(ctx, ds)
		do.Tables = append(do.Tables, dt)
	}
}

type differingRow struct {
	fam *family
	row *row
	cmp compared
	at  DifferenceAt
}

type diffFound struct {
	differingRow
	index int
}

type diffSearch struct {
	first, all *sightings[differingRow]
	found      []*diffFound
}

func newDiffSearch() *diffSearch {
	simpler := func(a, b differingRow) bool { return a.fam.simpler(a.row, b.row) }
	keyOf := func(d differingRow) string { return d.at.key() }
	said := func(r differingRow) string { return r.at.Message() }
	return &diffSearch{first: &sightings[differingRow]{simpler: simpler, keyOf: keyOf, said: said}, all: &sightings[differingRow]{simpler: simpler, keyOf: keyOf, said: said}}
}

func (ds *diffSearch) note(f *family, rw *row, c compared, from string) {
	for i, d := range c.diffs {
		got := differingRow{fam: f, row: rw, cmp: c, at: d}
		if i == 0 && from == "" {
			ds.first.add(f.cfg.Table, d.key(), rw.id, from, got)
		}
		ds.all.add(f.cfg.Table, d.key(), rw.id, from, got)
	}
}

func (ds *diffSearch) tally(dt *DiffTable, f *family, rw *row, c compared) {
	switch c.status {
	case diffSame:
		dt.Compared++
	case diffDiffers:
		dt.Compared++
		dt.Differing++
		ds.note(f, rw, c, "")
	case rowNotRun:
		dt.NotRun++
	default:
		if c.refused {
			dt.Discarded++
			dt.Discards = append(dt.Discards, Discard{Case: rw.id, Reason: c.reason})
			return
		}
		dt.Unjudged++
		dt.UnjudgedCases = append(dt.UnjudgedCases, unjudgedRow(rw, c.reason))
	}
}

func (e *engine) findDifferences(ctx context.Context, ds *diffSearch) {
	for _, s := range ds.first.list {
		e.addDifference(ds, s)
	}
	covered := func(_, key string) bool {
		return slices.ContainsFunc(ds.found, func(fd *diffFound) bool {
			listed := func(d DifferenceAt) bool { return d.key() == key }
			return fd.at.key() == key || slices.ContainsFunc(e.out.Differential.Counterexamples[fd.index].Others, listed)
		})
	}
	for i := 0; ; i++ {
		if i == len(ds.found) {
			s := ds.all.uncovered(covered)
			if s == nil {
				return
			}
			e.addDifference(ds, s)
		}
		e.shrinkDiff(ctx, ds, ds.found[i])
	}
}

func (e *engine) addDifference(ds *diffSearch, s *sighting[differingRow]) {
	b := s.best
	if s.from != "" || slices.ContainsFunc(ds.found, func(fd *diffFound) bool { return fd.row.id == b.row.id }) {
		b.row = e.renamed(b.fam, b.row)
	}
	do := e.out.Differential
	do.Counterexamples = append(do.Counterexamples, Difference{Table: b.fam.cfg.Table, Specification: b.fam.ref.spec, Seed: b.row.seed, Case: b.row.id,
		Step: b.at.Step, Path: b.at.Path, Application: b.at.Application, Reference: b.at.Reference, Original: b.row.report(), Shrunk: b.row.report(),
		Also: ds.all.also(s.in, s.key, b.row.id), Others: b.cmp.besides(b.at), FoundShrinking: s.from})
	ds.found = append(ds.found, &diffFound{differingRow: b, index: len(do.Counterexamples) - 1})
	if s.from != "" {
		e.note("shrinking differential %s %s found another difference: %s", b.fam.cfg.Table, s.from, b.row.id)
	}
}

func (e *engine) writeRowFiles(rw *row) error {
	for _, fl := range rw.files {
		for _, dir := range []string{e.dir, e.reference.dir} {
			if err := writeInCopy(dir, e.root, fl.Path, []byte(fl.Content)); err != nil {
				return err
			}
		}
	}
	return nil
}

func (e *engine) compareRows(ctx context.Context, r *tableRef, rows []*row) map[string]compared {
	defer e.removeFiles(rows, e.dir, e.reference.dir)
	out := map[string]compared{}
	want := map[string]bool{}
	var ready []*row
	for _, rw := range rows {
		if rw.bad != "" {
			out[rw.id] = compared{status: rowDiscarded, refused: true, reason: rw.bad}
			continue
		}
		if err := e.writeRowFiles(rw); err != nil {
			out[rw.id] = compared{status: rowDiscarded, reason: err.Error()}
			continue
		}
		want[rw.id] = true
		ready = append(ready, rw)
	}
	if len(ready) == 0 {
		return out
	}
	rep := e.loadSpec(r, ready)
	if rep.ExitCode() != 0 {
		for _, rw := range ready {
			out[rw.id] = compared{status: rowDiscarded, refused: true, reason: "refused by proctor validate: " + firstFinding(rep)}
		}
		return out
	}
	maps.Copy(out, e.compareSpecs(ctx, rep, r.spec, want))
	return out
}

func (e *engine) compareSpecs(ctx context.Context, rep *integrity.Report, spec string, want map[string]bool) map[string]compared {
	out := map[string]compared{}
	if why := e.haltReason(ctx); why != "" {
		for id := range want {
			out[id] = compared{status: rowNotRun, reason: why}
		}
		return out
	}
	specs := runner.OnlyScenarios(specAt(rep.Specs, spec), want)
	if len(specs) == 0 {
		for id := range want {
			out[id] = compared{status: rowDiscarded, reason: spec + " has no scenario for it once rewritten to take it"}
		}
		return out
	}
	app := side{dir: e.dir, env: e.env, run: e.p.Run}
	results := make([]map[string]sideResult, 2)
	for i, s := range []side{app, *e.reference} {
		run, err := e.runOn(ctx, s, rep, specs, false)
		if err != nil {
			who := []string{"the application", "the reference"}[i]
			if reason, ok := refusedByDrivers(err); ok {
				for id := range want {
					out[id] = compared{status: rowDiscarded, refused: true, reason: who + ": " + reason}
				}
				return out
			}
			why := e.cantRun("the cases couldn't run against "+who, err)
			for id := range want {
				out[id] = compared{status: rowNotRun, reason: why}
			}
			return out
		}
		results[i] = map[string]sideResult{}
		for _, sc := range run.Scenarios {
			if want[sc.ID] {
				results[i][sc.ID] = sideResult{sc: sc, judged: e.judge(run, sc).withoutState()}
			}
		}
	}
	for id := range want {
		out[id] = e.compareOne(results[0][id], results[1][id])
	}
	return out
}

type sideResult struct {
	sc     runner.ScenarioResult
	judged rowResult
}

func (e *engine) compareOne(a, b sideResult) compared {
	for i, s := range []sideResult{a, b} {
		who := []string{"against the application", "against the reference"}[i]
		if s.sc.ID == "" {
			return compared{status: rowDiscarded, reason: "the run " + who + " reported no result for it"}
		}
		r := s.judged
		switch {
		case r.status == rowPassed || r.status == rowFailed || r.onLog:
		case r.status == rowNotRun:
			return compared{status: rowNotRun, reason: r.reason}
		default:
			return compared{status: rowDiscarded, reason: who + ": " + r.reason}
		}
	}
	bf, skippedOn := map[string]any{}, map[string]bool{}
	for _, st := range b.sc.Steps {
		if f, ok := st.Fact(); ok && st.Phase == runner.PhaseVerification {
			bf[st.ID], skippedOn[st.ID] = f, st.AfterSkippedAct
		}
	}
	var steps, skipped []string
	var diffs []DifferenceAt
	for _, st := range a.sc.Steps {
		af, ok := st.Fact()
		if !ok || st.Phase != runner.PhaseVerification {
			continue
		}
		rf, ok := bf[st.ID]
		if !ok {
			continue
		}
		steps = append(steps, st.ID)
		if st.AfterSkippedAct || skippedOn[st.ID] {
			skipped = append(skipped, st.ID)
		}
		for _, p := range e.p.Campaign.Differential.Compare {
			av, aok, err := selectFact(p, af)
			if err != nil {
				return compared{status: rowDiscarded, reason: fmt.Sprintf("step %s: %s: %v", st.ID, p, err)}
			}
			rv, rok, err := selectFact(p, rf)
			if err != nil {
				return compared{status: rowDiscarded, reason: fmt.Sprintf("step %s: %s: %v", st.ID, p, err)}
			}
			if aok == rok && (!aok || expr.Equal(av, rv)) {
				continue
			}
			d := DifferenceAt{Step: st.ID, Path: p, Application: FactAt{Found: aok}, Reference: FactAt{Found: rok}}
			if aok {
				d.Application.Value = e.p.Show(av)
			}
			if rok {
				d.Reference.Value = e.p.Show(rv)
			}
			diffs = append(diffs, d)
		}
	}
	if len(steps) == 0 {
		return compared{status: rowDiscarded, reason: "no step of it gave a fact against both the application and the reference"}
	}
	if len(diffs) > 0 {
		return compared{status: diffDiffers, diffs: diffs, steps: steps, skipped: skipped}
	}
	return compared{status: diffSame, steps: steps, skipped: skipped}
}

func (e *engine) shrinkDiff(ctx context.Context, ds *diffSearch, fd *diffFound) {
	d := &e.out.Differential.Counterexamples[fd.index]
	kept := map[string]compared{fd.row.key: fd.cmp}
	cur, s := e.shrinkRow(ctx, fd.fam, fd.row, *e.p.Campaign.Budget.Shrink, func(cand *row) attempt {
		c := e.compareRows(e.wall, fd.fam.ref, []*row{cand})[cand.id]
		ds.note(fd.fam, cand, c, d.Case)
		_, same := c.differsAt(fd.at)
		keep := same && c.nothingNew(fd.cmp)
		if keep {
			kept[cand.key] = c
		}
		return attempt{counted: c.status == diffDiffers || c.status == diffSame, keep: keep}
	})
	d.Shrunk, d.Shrink, d.Others = cur.report(), s, kept[cur.key].besides(fd.at)
	if at, ok := kept[cur.key].differsAt(fd.at); ok && at.Message() != fd.at.Message() {
		d.Application, d.Reference, d.OriginalSaid = at.Application, at.Reference, fd.at.Message()
	}
	e.note("shrank differential %s %s: %s after %s", d.Table, d.Case, s.Result, plural.Count(s.Attempts, "run"))
}

func (do *DifferentialOutcome) result(c *model.Discovery) keyResult {
	if do == nil || c.Differential == nil {
		return keyResult{}
	}
	k := keyResult{found: len(do.Counterexamples)}
	n := 0
	for _, t := range do.Tables {
		n += t.Compared
		if t.Compared == 0 {
			k.inconclusive = append(k.inconclusive, fmt.Sprintf("differential table %s: no case ran to a pass or a failure against both the application and the reference", t.Table))
		}
		if t.MaxDiscard != nil && float64(t.Discarded) > *t.MaxDiscard*float64(t.Cases) {
			k.inconclusive = append(k.inconclusive, fmt.Sprintf("differential table %s: %d of its %d cases were discarded, more than max_discard %v allows", t.Table, t.Discarded, t.Cases, *t.MaxDiscard))
		}
		if t.Unjudged > 0 {
			k.inconclusive = append(k.inconclusive, fmt.Sprintf("differential table %s: %d of its %s couldn't be compared; the first, %s: %s; %s", t.Table, t.Unjudged, plural.Count(t.Cases, "case"), t.UnjudgedCases[0].Case, t.UnjudgedCases[0].Reason, runUnjudgedCompare))
		}
		if t.NotRun > 0 {
			k.inconclusive = append(k.inconclusive, fmt.Sprintf("differential table %s: %d of its %s weren't compared", t.Table, t.NotRun, plural.Count(t.Cases, "case")))
		}
	}
	if len(do.Tables) == 0 {
		k.inconclusive = append(k.inconclusive, "differential: no table was compared")
	}
	k.summary = fmt.Sprintf("compared %s against the reference: %s", plural.Count(n, "case"), plural.Count(len(do.Counterexamples), "difference"))
	return k
}

func (e *engine) replayDiffRow(d Difference, input string, saved Row) ReplayRun {
	out := ReplayRun{Input: input}
	r, err := e.ref(d.Table)
	if err != nil {
		out.Status, out.Reason = ReplayDiscarded, err.Error()
		return out
	}
	rw, err := e.rowFrom(r, d.Case, saved)
	if err != nil {
		out.Status, out.Reason = ReplayDiscarded, err.Error()
		return out
	}
	if !slices.Contains(e.p.Campaign.Differential.Compare, d.Path) {
		out.Status, out.Reason = ReplayDiscarded, "the campaign no longer compares "+d.Path+", so whether it still differs can't be told"
		return out
	}
	c := e.compareRows(e.wall, r, []*row{rw})[rw.id]
	if (c.status == diffDiffers || c.status == diffSame) && !slices.Contains(c.steps, d.Step) {
		out.Status, out.Reason = ReplayDiscarded, "step "+d.Step+" gave no fact against both the application and the reference, so whether it still differs can't be told"
		return out
	}
	same, reproduced := c.differsAt(DifferenceAt{Step: d.Step, Path: d.Path})
	switch {
	case reproduced:
		out.Status, out.Step, out.Path = Reproduces, same.Step, same.Path
	case slices.Contains(c.skipped, d.Step):
		out.Status, out.Reason = ReplayDiscarded, "step "+d.Step+" ran after an act that was skipped, so whether it still differs can't be told"
	case c.status == diffDiffers:
		out.Status, out.Step, out.Path, out.Reason = DoesNotReproduce, c.diffs[0].Step, c.diffs[0].Path, "another step or path differs"
	case c.status == diffSame:
		out.Status = DoesNotReproduce
	default:
		out.Status, out.Reason = ReplayDiscarded, c.reason
	}
	return out
}

func (e *engine) replayDifference(ctx context.Context, d Difference) Replayed {
	rp := Replayed{Key: KeyDifferential, Table: d.Table, Case: d.Case}
	why := e.tableSpec(d.Table, d.Specification)
	bound := d
	var err error
	if why == "" {
		if bound.Original, err = e.bindRow(d.Table, d.Case, d.Original); err == nil {
			bound.Shrunk, err = e.bindRow(d.Table, d.Case, d.Shrunk)
		}
		if err != nil {
			why = err.Error()
		}
	}
	if why == "" && ctx.Err() != nil {
		why = e.notRunReason()
	}
	if why != "" {
		rp.Runs = discardedRuns(why, InputOriginal, InputShrunk)
		return rp
	}
	rp.Runs = []ReplayRun{e.replayDiffRow(bound, InputOriginal, bound.Original), e.replayDiffRow(bound, InputShrunk, bound.Shrunk)}
	rp.found.diff = &bound
	return rp
}

func (e *engine) promoteDifference(ctx context.Context, d Difference, input string) Promoted {
	pr := Promoted{Key: KeyDifferential, Table: d.Table, Case: d.Case, Input: input}
	if ctx.Err() != nil {
		pr.Rerun, pr.Reason = ReplayDiscarded, e.notRunReason()
		return pr
	}
	ce := Counterexample{Table: d.Table, Specification: d.Specification, Case: promotedDiffPrefix + d.Case, Shrunk: d.Shrunk}
	if err := e.writePromoted(ce, &pr); err != nil {
		pr.Rerun, pr.Reason = ReplayDiscarded, err.Error()
		return pr
	}
	saved, err := readPromoted(d.Table, pr.File)
	if err != nil {
		pr.Rerun, pr.Reason = ReplayDiscarded, err.Error()
		return pr
	}
	rp := e.replayDiffRow(d, inputPromoted, saved)
	pr.Rerun, pr.Reason = rp.Status, rp.Reason
	return pr
}

func selectFact(p string, fact any) (any, bool, error) {
	path, err := expr.ParseQuery(p)
	if err != nil {
		return nil, false, err
	}
	if !path.Wildcard() {
		v, ok := path.Select(fact)
		return v, ok, nil
	}
	got := map[string]any{}
	path.Each(fact, func(at string, v any) { got[at] = v })
	return got, len(got) > 0, nil
}
