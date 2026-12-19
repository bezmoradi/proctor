package discover

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"proctor/internal/integrity"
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
	Replayed        []DiffReplayed   `json:"replayed,omitempty"`
	Promoted        []Promoted       `json:"promoted,omitempty"`
}

type DiffTable struct {
	Table         string    `json:"table"`
	Specification string    `json:"specification"`
	Cases         int       `json:"cases"`
	Compared      int       `json:"compared"`
	Differing     int       `json:"differing"`
	Discarded     int       `json:"discarded"`
	NotRun        int       `json:"not_run"`
	MaxDiscard    *float64  `json:"max_discard,omitempty"`
	Discards      []Discard `json:"discards,omitempty"`
}

type FactAt struct {
	Found bool   `json:"found"`
	Value string `json:"value,omitempty"`
}

type Difference struct {
	Table         string   `json:"table"`
	Specification string   `json:"specification"`
	Seed          int64    `json:"seed,omitempty"`
	Case          string   `json:"case"`
	Step          string   `json:"step"`
	Path          string   `json:"path"`
	Application   FactAt   `json:"application"`
	Reference     FactAt   `json:"reference"`
	Original      Row      `json:"original"`
	Shrunk        Row      `json:"shrunk"`
	Shrink        Shrink   `json:"shrink"`
	Also          []string `json:"also_differed,omitempty"`
}

type DiffReplayed struct {
	Table  string `json:"table"`
	Case   string `json:"case"`
	Row    string `json:"row"`
	Status string `json:"status"`
	Reason string `json:"reason,omitempty"`
	Step   string `json:"step,omitempty"`
	Path   string `json:"path,omitempty"`
}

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
	status string
	reason string
	step   string
	path   string
	app    FactAt
	ref    FactAt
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
	d := e.p.Campaign.Differential
	if d == nil || e.p.replaying() && len(e.p.ReplayDifferences) == 0 {
		fn()
		return
	}
	do := &DifferentialOutcome{Reference: slices.Sorted(maps.Keys(d.Reference.EnvironmentVar)), Compare: d.Compare, Logs: e.p.Reference.Copy.LogDir, Tables: []DiffTable{}, Counterexamples: []Difference{}}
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
		var found []*diffFound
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
				found = e.tally(&dt, found, cf, rw, res[rw.id])
			}
			e.note("differential table %s: %d cases compared", table, len(batch))
		}
		for _, fd := range found {
			e.shrinkDiff(ctx, fd)
		}
		do.Tables = append(do.Tables, dt)
	}
}

type diffFound struct {
	fam *family
	row *row
	cmp compared
	at  int
}

func (e *engine) tally(dt *DiffTable, list []*diffFound, f *family, rw *row, c compared) []*diffFound {
	switch c.status {
	case diffSame:
		dt.Compared++
	case diffDiffers:
		dt.Compared++
		dt.Differing++
		do := e.out.Differential
		for _, fd := range list {
			if fd.cmp.step == c.step && fd.cmp.path == c.path {
				do.Counterexamples[fd.at].Also = append(do.Counterexamples[fd.at].Also, rw.id)
				return list
			}
		}
		d := Difference{Table: dt.Table, Specification: dt.Specification, Seed: rw.seed, Case: rw.id, Step: c.step, Path: c.path, Application: c.app, Reference: c.ref,
			Original: rw.report(), Shrunk: rw.report()}
		do.Counterexamples = append(do.Counterexamples, d)
		return append(list, &diffFound{fam: f, row: rw, cmp: c, at: len(do.Counterexamples) - 1})
	case rowNotRun:
		dt.NotRun++
	default:
		dt.Discarded++
		dt.Discards = append(dt.Discards, Discard{Case: rw.id, Reason: c.reason})
	}
	return list
}

func (e *engine) writeRowFiles(rw *row) error {
	for _, fl := range rw.files {
		for _, dir := range []string{e.dir, e.reference.dir} {
			full := filepath.Join(dir, filepath.FromSlash(e.root+"/"+fl.Path))
			if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
				return err
			}
			if err := os.WriteFile(full, []byte(fl.Content), 0o644); err != nil {
				return err
			}
		}
	}
	return nil
}

func (e *engine) compareRows(ctx context.Context, r *tableRef, rows []*row) map[string]compared {
	out := map[string]compared{}
	want := map[string]bool{}
	var ready []*row
	for _, rw := range rows {
		if rw.bad != "" {
			out[rw.id] = compared{status: rowDiscarded, reason: rw.bad}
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
			out[rw.id] = compared{status: rowDiscarded, reason: "refused by proctor validate: " + firstFinding(rep)}
		}
		return out
	}
	maps.Copy(out, e.compareSpecs(ctx, rep, r.spec, want))
	return out
}

func (e *engine) compareSpecs(ctx context.Context, rep *integrity.Report, spec string, want map[string]bool) map[string]compared {
	out := map[string]compared{}
	if e.stop != "" || ctx.Err() != nil {
		for id := range want {
			out[id] = compared{status: rowNotRun, reason: e.notRunReason()}
		}
		return out
	}
	var specs []runner.SpecFile
	for _, sf := range rep.Specs {
		if sf.Path != spec {
			continue
		}
		cp := *sf.Spec
		cp.Scenarios = nil
		for _, sc := range sf.Spec.Scenarios {
			if want[sc.ID] {
				cp.Scenarios = append(cp.Scenarios, sc)
			}
		}
		specs = append(specs, runner.SpecFile{Path: sf.Path, Spec: &cp})
	}
	app := side{dir: e.dir, env: e.env, run: e.p.Run}
	results := make([]map[string]runner.ScenarioResult, 2)
	for i, s := range []*side{&app, e.reference} {
		run, err := s.run(ctx, s.dir, s.env, rep, specs, false)
		if err != nil {
			who := []string{"the application", "the reference"}[i]
			if se, ok := errors.AsType[*runner.SetupError](err); ok && (se.ExitCode == runner.ExitInvalid || se.ExitCode == runner.ExitIntegrity) {
				for id := range want {
					out[id] = compared{status: rowDiscarded, reason: who + ": refused by the drivers' checks: " + strings.Join(se.Msgs, "; ")}
				}
				return out
			}
			e.stop = "the cases couldn't run against " + who + ": " + err.Error()
			for id := range want {
				out[id] = compared{status: rowNotRun, reason: e.stop}
			}
			return out
		}
		results[i] = map[string]runner.ScenarioResult{}
		for _, sc := range run.Scenarios {
			if want[sc.ID] {
				results[i][sc.ID] = sc
			}
		}
	}
	for id := range want {
		out[id] = e.compareOne(results[0][id], results[1][id])
	}
	return out
}

func (e *engine) compareOne(a, b runner.ScenarioResult) compared {
	for i, sc := range []runner.ScenarioResult{a, b} {
		who := []string{"against the application", "against the reference"}[i]
		if sc.ID == "" {
			return compared{status: rowDiscarded, reason: "the run " + who + " reported no result for it"}
		}
		r := e.judge(sc)
		switch r.status {
		case rowPassed, rowFailed:
		case rowNotRun:
			return compared{status: rowNotRun, reason: r.reason}
		default:
			return compared{status: rowDiscarded, reason: who + ": " + r.reason}
		}
	}
	bf := map[string]any{}
	for _, st := range b.Steps {
		if f, ok := st.Fact(); ok && st.Phase == runner.PhaseVerification {
			bf[st.ID] = f
		}
	}
	both := 0
	for _, st := range a.Steps {
		af, ok := st.Fact()
		if !ok || st.Phase != runner.PhaseVerification {
			continue
		}
		rf, ok := bf[st.ID]
		if !ok {
			continue
		}
		both++
		for _, p := range e.p.Campaign.Differential.Compare {
			av, aok, err := e.p.Select(p, af)
			if err != nil {
				return compared{status: rowDiscarded, reason: fmt.Sprintf("step %s: %s: %v", st.ID, p, err)}
			}
			rv, rok, err := e.p.Select(p, rf)
			if err != nil {
				return compared{status: rowDiscarded, reason: fmt.Sprintf("step %s: %s: %v", st.ID, p, err)}
			}
			if aok == rok && (!aok || e.p.Equal(av, rv)) {
				continue
			}
			c := compared{status: diffDiffers, step: st.ID, path: p, app: FactAt{Found: aok}, ref: FactAt{Found: rok}}
			if aok {
				c.app.Value = e.p.Show(av)
			}
			if rok {
				c.ref.Value = e.p.Show(rv)
			}
			return c
		}
	}
	if both == 0 {
		return compared{status: rowDiscarded, reason: "no step of it gave a fact against both the application and the reference"}
	}
	return compared{status: diffSame}
}

func (e *engine) shrinkDiff(ctx context.Context, fd *diffFound) {
	d := &e.out.Differential.Counterexamples[fd.at]
	cur, s := e.shrinkRow(ctx, fd.fam, fd.row, func(cand *row) attempt {
		c := e.compareRows(e.wall, fd.fam.ref, []*row{cand})[cand.id]
		switch c.status {
		case diffDiffers:
			return attempt{counted: true, keep: c.step == fd.cmp.step && c.path == fd.cmp.path}
		case diffSame:
			return attempt{counted: true}
		}
		return attempt{}
	})
	e.build(fd.fam, cur.id, cur.seed, cur.vals)
	d.Shrunk, d.Shrink = cur.report(), s
	e.note("shrank differential %s %s: %s after %d runs", d.Table, d.Case, s.Result, s.Attempts)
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
		if t.NotRun > 0 {
			k.inconclusive = append(k.inconclusive, fmt.Sprintf("differential table %s: %d of its %d cases weren't compared", t.Table, t.NotRun, t.Cases))
		}
	}
	if len(do.Tables) == 0 {
		k.inconclusive = append(k.inconclusive, "differential: no table was compared")
	}
	k.summary = fmt.Sprintf("compared %d case(s) against the reference: %d difference(s)", n, len(do.Counterexamples))
	return k
}

func (do *DifferentialOutcome) replayCounts() (int, int) {
	if do == nil {
		return 0, 0
	}
	repro, discarded := 0, 0
	for _, r := range do.Replayed {
		switch {
		case r.Row != "original" && r.Status == Reproduces:
			repro++
		case r.Status == ReplayDiscarded:
			discarded++
		}
	}
	return repro, discarded
}

func (e *engine) replayDiff(d Difference, which string, saved Row) DiffReplayed {
	out := DiffReplayed{Table: d.Table, Case: d.Case, Row: which}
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
	c := e.compareRows(e.wall, r, []*row{rw})[rw.id]
	switch c.status {
	case diffDiffers:
		out.Step, out.Path = c.step, c.path
		out.Status = Reproduces
		if c.step != d.Step || c.path != d.Path {
			out.Status, out.Reason = DoesNotReproduce, "another step or path differs"
		}
	case diffSame:
		out.Status = DoesNotReproduce
	default:
		out.Status, out.Reason = ReplayDiscarded, c.reason
	}
	return out
}

func (e *engine) replayDifferential(ctx context.Context) {
	do := e.out.Differential
	if len(e.p.ReplayDifferences) == 0 || do == nil || e.reference == nil {
		return
	}
	do.Replayed = []DiffReplayed{}
	for _, d := range e.p.ReplayDifferences {
		if ctx.Err() != nil {
			do.Replayed = append(do.Replayed, DiffReplayed{Table: d.Table, Case: d.Case, Row: "shrunk", Status: ReplayDiscarded, Reason: e.notRunReason()})
			continue
		}
		do.Replayed = append(do.Replayed, e.replayDiff(d, "original", d.Original))
		last := e.replayDiff(d, "shrunk", d.Shrunk)
		do.Replayed = append(do.Replayed, last)
		e.note("replayed differential %s %s: %s", d.Table, d.Case, last.Status)
		if last.Status == Reproduces {
			do.Counterexamples = append(do.Counterexamples, d)
		}
	}
}

func (e *engine) promoteDifferential(ctx context.Context) {
	do := e.out.Differential
	if e.p.Promote == "" || do == nil || e.reference == nil {
		return
	}
	for _, d := range do.Counterexamples {
		pr := Promoted{Table: d.Table, Case: d.Case, File: filepath.Join(e.p.Promote, promotedDiffPrefix+d.Case+".yaml")}
		ce := Counterexample{Table: d.Table, Specification: d.Specification, Case: promotedDiffPrefix + d.Case, Shrunk: d.Shrunk}
		switch {
		case ctx.Err() != nil:
			pr.Rerun, pr.Reason = ReplayDiscarded, e.notRunReason()
		default:
			if err := e.writePromoted(ce, &pr); err != nil {
				pr.Rerun, pr.Reason = ReplayDiscarded, err.Error()
				break
			}
			saved, err := readPromoted(d.Table, pr.File)
			if err != nil {
				pr.Rerun, pr.Reason = ReplayDiscarded, err.Error()
				break
			}
			rp := e.replayDiff(d, "promoted", saved)
			pr.Rerun, pr.Reason = rp.Status, rp.Reason
		}
		do.Promoted = append(do.Promoted, pr)
		e.note("promoted differential %s %s to %s; its rerun from the file: %s", d.Table, d.Case, pr.File, pr.Rerun)
	}
}
