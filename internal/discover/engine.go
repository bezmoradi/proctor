package discover

import (
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"go.yaml.in/yaml/v3"

	"github.com/bezmoradi/proctor/protocol/plural"
	"proctor/internal/integrity"
	"proctor/internal/lifecycle"
	"proctor/internal/model"
	"proctor/internal/runlog"
	"proctor/internal/runner"
	"proctor/internal/workcopy"
)

type Plan struct {
	RepoDir     string
	Files       []string
	ConfigPath  string
	Prepare     string
	PrepareLock string
	SharedDir   string
	Copy        workcopy.Env
	Campaign    *model.Discovery
	CampaignSum string
	Replay      Saved
	ReplayFrom  string
	Promote     string
	Run         RunFunc
	Describe    func(runner.Assertion) string
	Progress    func(string)

	Reference *Reference
	Show      func(v any) string
}

const (
	rowPassed    = "passed"
	rowFailed    = "failed"
	rowDiscarded = "discarded"
	rowNotRun    = "not_run"
	batchSize    = 25
	copyLabel    = "discover"
	filePrefix   = "discover-"
	leftDirty    = "a run left state behind, so no later run was judged: "
)

type rowResult struct {
	status    string
	reason    string
	fails     []Failure
	skipped   []string
	saw       []sight
	refused   bool
	invariant bool
	onLog     bool
	unseen    bool
	unread    bool
	unjudged  []string
	logs      []Failure
}

func (r rowResult) withoutCatch() rowResult {
	if len(r.fails) == 0 || r.fails[0].Invariant == "" {
		return r
	}
	return rowResult{status: rowDiscarded, reason: leftReason(r.fails, r.skipped)}
}

func (r rowResult) withoutState() rowResult {
	left := slices.DeleteFunc(slices.Clone(r.fails), func(f Failure) bool { return f.Invariant == "" })
	if len(left) == 0 {
		return r
	}
	return rowResult{status: rowDiscarded, reason: leftReason(left, r.skipped)}
}

type tableRef struct {
	spec  string
	table *model.Table
	raw   []byte
	keys  map[string]bool
}

type family struct {
	ref       *tableRef
	cfg       model.CaseFamily
	cols      []*column
	rep       *Family
	seen      map[string]bool
	exercised map[string]bool
	observed  sightLog
	needs     []*need
	ran       []RanCase
	took      time.Duration
	listed    [][]value
}

type need struct {
	class        string
	rows, passed int
	saw          sightLog
}

type row struct {
	id    string
	seed  int64
	vals  []value
	node  *yaml.Node
	files []File
	hits  []string
	key   string
	text  string
	bad   string
}

type engine struct {
	p         *Plan
	out       *Outcome
	dir       string
	env       map[string]string
	root      string
	wall      context.Context
	stop      string
	tables    map[string]*tableRef
	cut       bool
	base      *integrity.Report
	scenarios map[string]scenarioRef
	imp       *implications
	dirty     string
	src       string
	from      integrity.Source
	ran       []*ranRows
	reference *side
	controls  []FaultControl
	nexts     map[int64]int
	shapes    logShapes
	log       *slog.Logger
}

type RunFunc func(ctx context.Context, dir string, env map[string]string, rep *integrity.Report, specs []runner.SpecFile, derived bool) (*runner.Outcome, error)

func (p Plan) replaying() bool {
	return p.Replay.any()
}

func (p Plan) referenced() bool {
	return p.Campaign.Differential != nil && (!p.replaying() || len(p.Replay.Differences) > 0)
}

func Run(ctx context.Context, p Plan) (*Outcome, error) {
	if err := lifecycle.Supported(); err != nil {
		return nil, err
	}
	c := p.Campaign
	if c == nil {
		return nil, errors.New("there is no discovery campaign to run")
	}
	generates := len(c.Cases) > 0 || len(c.Sequences) > 0 || c.Differential != nil
	if generates != (c.Budget != nil) || c.Budget != nil && (c.Budget.Cases == nil || c.Budget.Shrink == nil || len(c.Seeds) == 0) {
		return nil, errors.New("the discovery campaign gives seeds and budget without cases, sequences or differential, or lacks them with one; proctor validate refuses such a campaign (DSC-02)")
	}
	var wall time.Duration
	var budget *Budget
	if b := c.Budget; b != nil {
		var err error
		if wall, err = model.ParseDuration(b.Wall); err != nil {
			return nil, fmt.Errorf("budget.wall: %v", err)
		}
		budget = &Budget{Cases: *b.Cases, Wall: b.Wall, Shrink: *b.Shrink}
	}
	if p.referenced() && (p.Reference == nil || p.Show == nil) {
		return nil, errors.New("the campaign has differential, but proctor discover started no reference instance for it")
	}
	if (len(c.Expectations) > 0 || len(c.Cases) > 0) && p.Show == nil {
		return nil, errors.New("the campaign has cases or expectations, but proctor discover gave no way to hide secrets in the values it shows")
	}
	if len(p.CampaignSum) != sha256.Size*2 {
		return nil, errors.New("the campaign file's SHA-256 is missing, so the run couldn't say which campaign generated its cases")
	}
	prefix := workcopy.SourcePrefix
	if !p.referenced() {
		prefix = p.Copy.Prefix
	}
	src, err := workcopy.Snapshot(p.RepoDir, prefix, p.Files)
	if err != nil {
		return nil, err
	}
	handed := false
	out := &Outcome{Generator: Generator{Campaign: p.CampaignSum}, Seeds: append([]int64{}, c.Seeds...), Families: []Family{}, Counterexamples: []Counterexample{},
		Budget: budget, Logs: lifecycle.ShownPath(p.Copy.LogDir)}
	if !p.replaying() {
		out.Catalogue = newCatalogue(c.Catalogue)
	}
	defer func() {
		if handed {
			return
		}
		if err := workcopy.RemoveTree(src); err != nil {
			out.Leftovers = append(out.Leftovers, src)
		}
	}()
	if p.Prepare != "" && p.Copy.KeptEnv == "" {
		out.Prepare = p.Copy.Prepare(ctx, p.Prepare, p.PrepareLock, p.RepoDir, p.SharedDir)
		if !out.Prepare.OK() {
			out.Stopped = "the prepare script " + out.Prepare.Problem() + "; see " + out.Prepare.Log
			out.finish(p)
			return out, nil
		}
	}
	start := p.Copy.Start
	if !p.referenced() {
		start, handed = p.Copy.StartIn, true
	}
	cp := start(ctx, src, copyLabel, func(string) []string { return nil }, nil, func(ctx context.Context, dir string, env map[string]string) {
		e := &engine{p: &p, out: out, dir: dir, env: env, tables: map[string]*tableRef{}, src: src, nexts: map[int64]int{}, log: runlog.From(ctx)}
		e.withReference(ctx, func() {
			var wctx context.Context
			var cancel context.CancelFunc
			if wall > 0 {
				wctx, cancel = context.WithTimeout(ctx, wall)
			} else {
				wctx, cancel = context.WithCancel(ctx)
			}
			defer cancel()
			e.wall = wctx
			e.work(ctx)
		})
		if e.stop != "" {
			out.Stopped = e.stop
		}
	})
	out.Up, out.Down, out.LeftRunning, out.hidden = cp.Up, cp.Down, cp.LeftRunning, cp.Hidden
	out.Leftovers = append(out.Leftovers, cp.Leftovers...)
	if cp.Problem != "" {
		out.Stopped = cp.Problem
		if cp.Up != nil && !cp.Up.OK() {
			out.Stopped += "; see " + cp.Up.Log
		}
	}
	if cp.Down != nil && !cp.Down.OK() {
		msg := "the down script " + cp.Down.Problem() + "; it may have left containers, processes or images behind; see " + cp.Down.Log
		if out.Stopped != "" {
			msg = out.Stopped + "; " + msg
		}
		out.Stopped = msg
	}
	out.finish(p)
	return out, nil
}

func (e *engine) work(ctx context.Context) {
	base := e.load(nil)
	if base.Config == nil || base.ExitCode() != 0 {
		e.stop = "the copy of the working tree doesn't pass proctor validate: " + firstFinding(base)
		return
	}
	e.root, e.base = base.ProtectedRoot, base
	e.scenarios = map[string]scenarioRef{}
	for _, sf := range base.Specs {
		for i := range sf.Spec.Tables {
			t := &sf.Spec.Tables[i]
			if t.ID != "" {
				e.tables[t.ID] = &tableRef{spec: sf.Path, table: t}
			}
		}
		for i := range sf.Spec.Scenarios {
			sc := &sf.Spec.Scenarios[i]
			e.scenarios[sc.ID] = scenarioRef{path: sf.Path, spec: sf.Spec, sc: sc}
		}
	}
	if !e.probe(ctx) {
		return
	}
	e.out.begun = true
	if e.p.replaying() {
		e.replay(ctx)
	} else {
		e.imp = newImplications(e.p.Campaign.Implications)
		e.catalogue()
		e.checkpoints(ctx)
		e.implicationRuns(ctx)
		e.sequences(ctx)
		e.generate(ctx)
		e.runFaults()
		e.runExpectations()
		e.runDifferential(ctx)
		if e.imp != nil {
			e.imp.report(e.out)
			e.imp = nil
		}
	}
	e.promote(ctx)
	e.out.dirty = e.dirty
	if ctx.Err() != nil && e.stop == "" {
		e.stop = InterruptedStop
	}
	if why := e.haltReason(ctx); why != "" {
		e.log.Warn("campaign stopped early", "why", why)
	}
}

const InterruptedStop = "the run was interrupted (SIGINT, SIGTERM, SIGHUP or SIGPIPE)"

func (e *engine) probe(ctx context.Context) bool {
	out, err := e.run(ctx, e.base, nil, false, nil)
	switch {
	case err == nil && ctx.Err() != nil:
		e.stop = InterruptedStop
		return false
	case err == nil && out.Readiness != "ready":
		e.stop = "the environment wasn't ready before any part ran: " + strings.TrimPrefix(out.Readiness, "not ready: ")
		return false
	case err == nil:
		return true
	}
	if v, ok := errors.AsType[*violationError](err); ok {
		e.out.refused = runner.ExitIntegrity
		e.stop = "the configuration was refused before any part ran, as proctor run would refuse it: " + v.Error()
		return false
	}
	if se, ok := errors.AsType[*runner.SetupError](err); ok && se.ExitCode == runner.ExitInvalid {
		e.out.refused = se.ExitCode
		e.stop = "the configuration was refused before any part ran, as proctor run would refuse it: " + se.Error()
		return false
	}
	e.stop = "the drivers couldn't start before any part ran: " + err.Error()
	return false
}

func (e *engine) note(format string, args ...any) {
	line := fmt.Sprintf(format, args...)
	e.log.Info(line)
	if e.p.Progress != nil {
		e.p.Progress(line)
	}
}

func (e *engine) logJudged(held bool, status, reason string, fails []Failure, about ...any) {
	log := e.log.With(about...)
	if held {
		log.Info("case judged", "status", status)
		return
	}
	said := make([]string, len(fails))
	for i, f := range fails {
		said[i] = f.Where() + ": " + f.Message
	}
	log.Warn("case judged", "status", status, "reason", reason, "failures", said)
}

func (e *engine) ref(table string) (*tableRef, error) {
	r := e.tables[table]
	if r == nil {
		return nil, fmt.Errorf("no listed specification has a table %s", table)
	}
	if r.raw == nil {
		data, err := e.read(r.spec)
		if err != nil {
			return nil, err
		}
		r.raw = data
		r.keys = map[string]bool{}
		for i := range r.table.Rows {
			if n := &r.table.Rows[i]; n.Kind == yaml.SequenceNode && len(n.Content) > 1 {
				key, err := cellsKey(n.Content[1:], nil, nil)
				if err != nil {
					return nil, fmt.Errorf("%s: table %s row %d: %w", r.spec, table, i+1, err)
				}
				r.keys[key] = true
			}
		}
		if rep := e.loadSpec(r, nil); rep.ExitCode() != 0 {
			return nil, fmt.Errorf("%s doesn't pass proctor validate once rewritten to take generated rows: %s", r.spec, firstFinding(rep))
		}
	}
	return r, nil
}

func (e *engine) source() integrity.Source {
	if e.from != nil {
		return e.from
	}
	return integrity.WorkTreeSource{Root: e.dir}
}

func (e *engine) read(p string) ([]byte, error) {
	data, ok, err := e.source().ReadFile(p)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, fmt.Errorf("%s doesn't exist", p)
	}
	return data, nil
}

func (e *engine) load(files map[string][]byte) *integrity.Report {
	src, err := integrity.Overlay(e.source(), files)
	if err != nil {
		rep := &integrity.Report{}
		rep.AddInvalid("INT-15", e.p.ConfigPath, err.Error())
		return rep
	}
	if e.base != nil {
		return integrity.LoadChanged(src, e.base)
	}
	return integrity.Load(src, e.p.ConfigPath)
}

func (e *engine) loadSpec(r *tableRef, rows []*row) *integrity.Report {
	data, err := specWith(r, rows)
	if err != nil {
		rep := &integrity.Report{}
		rep.Findings = append(rep.Findings, integrity.Finding{Kind: integrity.Invalid, Rule: "INT-15", Path: r.spec, Message: err.Error()})
		return rep
	}
	return e.load(map[string][]byte{r.spec: data})
}

func firstFinding(rep *integrity.Report) string {
	if len(rep.Findings) == 0 {
		return "no finding was given"
	}
	f := rep.Findings[0]
	return strings.TrimSpace(f.Rule + " " + f.Path + ": " + f.Message)
}

func specWith(r *tableRef, rows []*row) ([]byte, error) {
	var doc yaml.Node
	if err := yaml.Unmarshal(r.raw, &doc); err != nil {
		return nil, err
	}
	if len(doc.Content) == 0 || doc.Content[0].Kind != yaml.MappingNode {
		return nil, fmt.Errorf("%s isn't a mapping", r.spec)
	}
	list := field(doc.Content[0], "tables")
	var target *yaml.Node
	if list != nil {
		for _, t := range list.Content {
			if id := field(t, "id"); id != nil && id.Value == r.table.ID {
				target = field(t, "rows")
			}
		}
	}
	if target == nil || target.Kind != yaml.SequenceNode {
		return nil, fmt.Errorf("%s has no rows list for table %s", r.spec, r.table.ID)
	}
	for _, rw := range rows {
		target.Content = append(target.Content, rw.node)
	}
	return encodeYAML(&doc)
}

func field(n *yaml.Node, key string) *yaml.Node {
	if n.Kind != yaml.MappingNode {
		return nil
	}
	for i := 0; i+1 < len(n.Content); i += 2 {
		if n.Content[i].Value == key {
			return n.Content[i+1]
		}
	}
	return nil
}

func flow(n *yaml.Node) (string, error) {
	c := copyNode(n)
	var set func(*yaml.Node)
	set = func(m *yaml.Node) {
		if m.Kind == yaml.MappingNode || m.Kind == yaml.SequenceNode {
			m.Style = yaml.FlowStyle
		}
		for _, k := range m.Content {
			set(k)
		}
	}
	set(c)
	data, err := yaml.Marshal(c)
	if err != nil {
		return "", fmt.Errorf("a value can't be written as YAML: %w", err)
	}
	return strings.TrimSuffix(string(data), "\n"), nil
}

func cellsKey(cells []*yaml.Node, files map[int][]byte, unwritten map[int]string) (string, error) {
	parts := make([]string, len(cells))
	for i, c := range cells {
		if k, ok := unwritten[i]; ok {
			parts[i] = k
			continue
		}
		if data, ok := files[i]; ok {
			sum := sha256.Sum256(data)
			parts[i] = "file:" + hex.EncodeToString(sum[:])
			continue
		}
		text, err := flow(c)
		if err != nil {
			return "", fmt.Errorf("cell %d: %w", i+1, err)
		}
		parts[i] = c.Tag + ":" + text
	}
	return strings.Join(parts, "\x00"), nil
}

func (e *engine) runRows(ctx context.Context, t *tableRef, rows []*row) map[string]rowResult {
	res := map[string]rowResult{}
	e.runSet(ctx, t, rows, res)
	e.removeFiles(rows, e.dir)
	for _, rw := range rows {
		r := res[rw.id]
		e.logJudged(r.status == rowPassed, r.status, r.reason, r.fails, "case", rw.id, "table", t.table.ID, "row", rw.text)
	}
	return res
}

func (e *engine) runSet(ctx context.Context, r *tableRef, rows []*row, res map[string]rowResult) []*runner.AppLogResult {
	if len(rows) == 0 {
		return nil
	}
	var ready []*row
	for _, rw := range rows {
		if rw.bad != "" {
			res[rw.id] = rowResult{status: rowDiscarded, refused: true, reason: rw.bad}
			continue
		}
		if why := e.haltReason(ctx); why != "" {
			res[rw.id] = rowResult{status: rowNotRun, reason: why}
			continue
		}
		if err := e.writeFiles(rw); err != nil {
			res[rw.id] = rowResult{status: rowDiscarded, reason: err.Error()}
			continue
		}
		ready = append(ready, rw)
	}
	rows = ready
	if len(rows) == 0 {
		return nil
	}
	split := func() []*runner.AppLogResult {
		h := len(rows) / 2
		first := e.runSet(ctx, r, rows[:h], res)
		return append(first, e.runSet(ctx, r, rows[h:], res)...)
	}
	rep := e.loadSpec(r, rows)
	if rep.ExitCode() != 0 {
		if len(rows) > 1 {
			return split()
		}
		res[rows[0].id] = rowResult{status: rowDiscarded, refused: true, reason: "refused by proctor validate: " + firstFinding(rep)}
		return nil
	}
	ids := map[string]bool{}
	for _, rw := range rows {
		ids[rw.id] = true
	}
	specs := runner.OnlyScenarios(specAt(rep.Specs, r.spec), ids)
	if len(specs) == 0 {
		for _, rw := range rows {
			res[rw.id] = rowResult{status: rowDiscarded, reason: r.spec + " has no scenario for it once rewritten to take it"}
		}
		return nil
	}
	byID := map[string]*row{}
	for _, rw := range rows {
		byID[rw.id] = rw
	}
	run, err := e.run(ctx, rep, specs, false, byID)
	if err != nil {
		if reason, ok := refusedByDrivers(err); ok {
			if len(rows) > 1 {
				return split()
			}
			res[rows[0].id] = rowResult{status: rowDiscarded, refused: true, reason: reason}
			return nil
		}
		why := e.cantRun("the generated cases couldn't run", err)
		for _, rw := range rows {
			res[rw.id] = rowResult{status: rowNotRun, reason: why}
		}
		return nil
	}
	var log logWindow
	for _, sc := range run.Scenarios {
		if ids[sc.ID] {
			res[sc.ID] = e.judge(run, sc)
			log = e.windowOf(run, sc)
		}
	}
	for _, rw := range rows {
		if _, ok := res[rw.id]; !ok {
			res[rw.id] = rowResult{status: rowDiscarded, reason: "the run reported no result for it"}
		}
	}
	switch {
	case log.shared && (log.blamesRow() || log.unread()):
		return e.judgeApart(r.table.ID, rows, log, res, split)
	case len(log.fails) == 0 && !log.unread():
		return nil
	}
	return []*runner.AppLogResult{log.al}
}

func (e *engine) judge(out *runner.Outcome, sc runner.ScenarioResult) rowResult {
	w := e.windowOf(out, sc)
	r := e.judgeIn(out, sc, w)
	r.logs = w.fails
	if r.status == rowDiscarded && !r.onLog {
		r.reason += w.clause()
	}
	return r
}

func (e *engine) judgeIn(out *runner.Outcome, sc runner.ScenarioResult, w logWindow) rowResult {
	if sc.DirtySince != "" {
		return rowResult{status: rowNotRun, reason: e.dirty}
	}
	if len(sc.InvariantErrors) > 0 {
		return rowResult{status: rowDiscarded, invariant: true, reason: invariantErrored(sc.InvariantErrors[0])}
	}
	cleaned := sc.Cleanup != runner.Fail && sc.Cleanup != runner.Error
	if fails := e.failures(sc, w); len(fails) > 0 && cleaned {
		return rowResult{status: rowFailed, fails: fails, skipped: skippedCleanup(sc), unjudged: unjudgedSteps(sc), saw: e.sights(sc)}
	}
	switch sc.Result {
	case runner.Pass:
		if out.Aborted && w.al != nil {
			return rowResult{status: rowNotRun, reason: e.notRunReason()}
		}
		return rowResult{status: rowPassed, saw: e.sights(sc)}
	case runner.Fail:
		if !cleaned {
			return rowResult{status: rowDiscarded, reason: e.cleanupReason(sc) + ", so the failure isn't counted"}
		}
		if w.onlyReason(sc) {
			return rowResult{status: rowDiscarded, onLog: true, unseen: w.onlyUnseen(), reason: w.failedText(), saw: e.sights(sc)}
		}
		return rowResult{status: rowDiscarded, reason: strings.TrimSpace("it failed without a failing assertion of a step: " + sc.Reason + " " + sc.Message)}
	}
	if sc.Reason == runner.ReasonAborted && e.wall.Err() != nil {
		return rowResult{status: rowNotRun, reason: e.notRunReason()}
	}
	reason, msg := strings.TrimSpace(string(sc.Result)+" "+sc.Reason), sc.Message
	if msg == "" {
		msg = w.unreadText(sc)
	}
	for _, st := range sc.Steps {
		if st.Result == runner.Fail || st.Result == runner.Error {
			reason += " at " + st.Phase + " step " + st.ID
			if msg == "" {
				msg = e.stepMessage(st)
			}
			break
		}
	}
	if where, why := unfinishedCleanup(sc); where != "" {
		reason += where
		if msg == "" {
			msg = why
		}
	}
	if msg != "" {
		reason += ": " + msg
	}
	return rowResult{status: rowDiscarded, unread: sc.Reason == runner.ReasonAppLogs && w.unread(), reason: reason}
}

func (e *engine) families() ([]*family, error) {
	var out []*family
	for _, cf := range e.p.Campaign.Cases {
		r, err := e.ref(cf.Table)
		if err != nil {
			return nil, err
		}
		f := &family{ref: r, cfg: cf, seen: map[string]bool{}, exercised: map[string]bool{},
			needs: needsOf(cf.Required),
			rep:   &Family{Table: cf.Table, Specification: r.spec, Seeds: []SeedCounts{}, MaxDiscard: cf.MaxDiscard, Exercised: []string{}}}
		for ci, name := range r.table.Columns[1:] {
			col := &column{name: name, dom: cf.Domains[name], asText: textColumn(r.table, ci+1)}
			if col.dom.Int != nil {
				col.hints = e.hints(r.table, ci+1)
			}
			if d := col.dom.File; d != nil {
				data, err := e.read(e.root + "/" + d.From)
				if err != nil {
					return nil, fmt.Errorf("table %s column %s: %v", cf.Table, name, err)
				}
				col.file = &fileSource{from: d.From, data: data}
				sum := sha256.Sum256(data)
				if e.out.sources == nil {
					e.out.sources = map[string]string{}
				}
				e.out.sources[e.root+"/"+d.From] = hex.EncodeToString(sum[:])
				if _, err := col.file.parse(); err != nil {
					return nil, fmt.Errorf("table %s column %s: %s: %v", cf.Table, name, d.From, err)
				}
			}
			f.cols = append(f.cols, col)
		}
		out = append(out, f)
	}
	return out, nil
}

func textColumn(t *model.Table, at int) bool {
	seen := false
	for i := range t.Rows {
		n := &t.Rows[i]
		if n.Kind != yaml.SequenceNode || at >= len(n.Content) {
			return false
		}
		if c := n.Content[at]; c.Kind != yaml.ScalarNode || c.ShortTag() != "!!str" {
			return false
		}
		seen = true
	}
	return seen
}

func (e *engine) generate(ctx context.Context) {
	if len(e.p.Campaign.Cases) == 0 {
		return
	}
	fams, err := e.families()
	if err != nil {
		e.stop = err.Error()
		return
	}
	c := e.p.Campaign
	total := *c.Budget.Cases
	cs := newCaseSearch()
	pc := &pace{}
	for fi, f := range fams {
		n := share(total, len(fams), fi) * len(c.Seeds)
		if f.rep.Sampled = f.list(n); f.listed != nil {
			n = len(f.listed)
			f.rep.Possible = n
		}
		pc.planned += n
	}
	for si, seed := range c.Seeds {
		for fi, f := range fams {
			if f.listed != nil {
				if si == 0 {
					e.runCases(ctx, cs, pc, f, noSeed, &f.rep.Counts, len(f.listed), func(i int) []value { return f.listed[i] })
					f.rep.settle(f.rep.Counts)
				}
				continue
			}
			n := share(total, len(fams), fi)
			sc := SeedCounts{Seed: seed}
			g := newGen(seed, f.cfg.Table)
			targets := make([][]func(*gen) value, len(f.cols))
			for i, col := range f.cols {
				targets[i] = col.targets(g, (n+3)/4)
			}
			e.runCases(ctx, cs, pc, f, seed, &sc.Counts, n, func(made int) []value {
				vals := make([]value, len(f.cols))
				for i, col := range f.cols {
					if made < len(targets[i]) {
						vals[i] = targets[i][made](g)
					} else {
						vals[i] = col.random(g)
					}
				}
				return vals
			})
			f.rep.Seeds = append(f.rep.Seeds, sc)
		}
	}
	if e.cut && ctx.Err() == nil && e.stop == "" && e.dirty == "" {
		e.out.Truncated = "budget.wall (" + c.Budget.Wall + ") ran out before every requested case ran" + pc.clause()
	}
	e.findCases(ctx, cs)
	for _, f := range fams {
		e.runWritten(ctx, f)
		e.out.Families = append(e.out.Families, f.summary())
	}
}

func (e *engine) runCases(ctx context.Context, cs *caseSearch, pc *pace, f *family, seed int64, sc *Counts, n int, give func(i int) []value) {
	sc.Requested = n
	from := seedLabel(seed)
	made := 0
	for made < n && e.haltReason(ctx) == "" {
		var batch []*row
		for made < n && len(batch) < batchSize {
			vals := give(made)
			made++
			e.nexts[seed]++
			pc.made++
			sc.Generated++
			rw, err := e.build(f, caseID(rowPrefix, seed, e.nexts[seed]), seed, vals)
			if err != nil {
				e.stop = err.Error()
				sc.NotRun++
				break
			}
			if f.seen[rw.key] || seed != noSeed && f.ref.keys[rw.key] {
				sc.Duplicate++
				continue
			}
			f.seen[rw.key] = true
			batch = append(batch, rw)
		}
		began := time.Now()
		res := e.runRows(e.wall, f.ref, batch)
		took := time.Since(began)
		var passed, failed, discarded, unjudged, notRun int
		cut := e.cutOff(len(batch), func(i int) (bool, bool) {
			r := res[batch[i].id]
			return r.status == rowNotRun, r.status == rowDiscarded && !r.refused
		})
		for i, rw := range batch {
			r := res[rw.id]
			if i == cut {
				notRun++
				continue
			}
			switch r.status {
			case rowPassed, rowFailed:
				f.keep(rw, r)
				if r.status == rowPassed {
					passed++
				} else {
					failed++
					cs.note(f, rw, r, "")
				}
			case rowDiscarded:
				if r.refused {
					discarded++
					f.rep.Discards = append(f.rep.Discards, Discard{Case: rw.id, Reason: r.reason})
					continue
				}
				unjudged++
				f.rep.UnjudgedCases = append(f.rep.UnjudgedCases, unjudgedRow(rw, r.reason))
			default:
				notRun++
			}
		}
		e.keepRan(f, batch, res)
		sc.Passed += passed
		sc.Failed += failed
		sc.Executed += passed + failed
		sc.Discarded += discarded
		sc.Unjudged += unjudged
		sc.NotRun += notRun
		e.note("%s table %s: %s: %d passed, %d failed, %d discarded%s, %d not run (%.1fs)", from, f.cfg.Table, plural.Count(len(batch), "case"), passed, failed, discarded, progressUnjudged(unjudged), notRun, took.Seconds())
		f.took += took
		pc.add(took, passed+failed+unjudged)
		e.warnPace(pc)
	}
	if made < n || sc.NotRun > 0 {
		e.cut = true
	}
}

func (f *family) simpler(a, b *row) bool {
	for i, col := range f.cols {
		sa, sb := col.size(a.vals[i]), col.size(b.vals[i])
		if sa != sb {
			return sa[0] < sb[0] || sa[0] == sb[0] && sa[1] < sb[1]
		}
	}
	return false
}

func (e *engine) writeFiles(rw *row) error {
	for _, fl := range rw.files {
		if err := writeInCopy(e.dir, e.root, fl.Path, []byte(fl.Content)); err != nil {
			return fmt.Errorf("column %s: %v", fl.Column, err)
		}
	}
	return nil
}

func (r *row) report() Row {
	return Row{Row: r.text, Files: r.files}
}

func (e *engine) build(f *family, id string, seed int64, vals []value) (*row, error) {
	rw := &row{id: id, seed: seed, vals: vals, node: &yaml.Node{Kind: yaml.SequenceNode, Style: yaml.FlowStyle}}
	rw.node.Content = append(rw.node.Content, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: id})
	contents := map[int][]byte{}
	unwritten := map[int]string{}
	for i, col := range f.cols {
		v := vals[i]
		p := ""
		if col.file != nil {
			if v.file == nil || v.file.problem != "" {
				rw.bad = "column " + col.name + ": the file couldn't be built from " + col.file.from
				unwritten[i] = "unbuilt:"
				if v.file != nil {
					rw.bad += ": " + v.file.problem
					unwritten[i] += v.file.problem
					for _, ed := range v.file.edits {
						unwritten[i] += "\x00" + ed.String()
					}
				}
				rw.node.Content = append(rw.node.Content, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: ""})
				continue
			}
			p = filePath(col.file.from, id, col.name)
			var edits []string
			for _, ed := range v.file.edits {
				edits = append(edits, ed.String())
			}
			rw.files = append(rw.files, File{Column: col.name, Path: p, Edits: edits, Content: string(v.file.content)})
			contents[i] = v.file.content
		}
		cell, err := col.cell(v, p, true)
		if err != nil {
			rw.bad = err.Error()
			unwritten[i] = "unwritten:" + v.key()
			cell = &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: ""}
		}
		rw.node.Content = append(rw.node.Content, cell)
		rw.hits = append(rw.hits, col.hits(v)...)
	}
	key, err := cellsKey(rw.node.Content[1:], contents, unwritten)
	if err != nil {
		return nil, fmt.Errorf("table %s case %s: %w", f.cfg.Table, id, err)
	}
	text, err := flow(rw.node)
	if err != nil {
		return nil, fmt.Errorf("table %s case %s: %w", f.cfg.Table, id, err)
	}
	rw.key, rw.text = key, text
	return rw, nil
}

func (f *family) summary() Family {
	out := *f.rep
	for _, sc := range out.Seeds {
		out.add(sc.Counts)
	}
	for _, col := range f.cols {
		for _, cl := range col.dom.Classes(col.name) {
			if f.classHit(col, cl) {
				out.Exercised = append(out.Exercised, cl)
			}
		}
	}
	out.Observed, out.RanCases = f.observed.report(), f.ran
	out.DurationMS = f.took.Milliseconds()
	out.Unvaried = out.Executed > 1 && !f.observed.varied()
	for _, n := range f.needs {
		req := Required{Class: n.class, Exercised: slices.Contains(out.Exercised, n.class), Rows: n.rows, Passed: n.passed}
		for _, o := range n.saw.report() {
			if slices.ContainsFunc(out.Observed, func(all Observed) bool { return all.Step == o.Step && all.Path == o.Path && all.varied() }) {
				req.Observed = append(req.Observed, o)
			}
		}
		out.Required = append(out.Required, req)
	}
	return out
}

func needsOf(required []string) []*need {
	out := make([]*need, len(required))
	for i, class := range required {
		out[i] = &need{class: class}
	}
	return out
}

func (f *family) keep(rw *row, r rowResult) {
	for _, h := range rw.hits {
		f.exercised[h] = true
	}
	f.observed.add(r.saw)
	f.ran = append(f.ran, RanCase{Case: rw.id, Result: r.status, Row: rw.text})
	for _, n := range f.needs {
		if !slices.ContainsFunc(rw.hits, func(h string) bool {
			return h == n.class || strings.HasSuffix(n.class, ".each") && strings.HasPrefix(h, strings.TrimSuffix(n.class, "each")+enumHit)
		}) {
			continue
		}
		n.rows++
		if r.status == rowPassed {
			n.passed++
		}
		n.saw.add(r.saw)
	}
}

func (f *family) classHit(col *column, class string) bool {
	if col.dom.Enum == nil {
		return f.exercised[class]
	}
	for i := range col.dom.Enum.Values {
		if !f.exercised[col.name+"."+enumHit+strconv.Itoa(i)] {
			return false
		}
	}
	return true
}

type attempt struct {
	counted bool
	keep    bool
	stop    string
}

type rowMove func(cur []value) func(k int) ([]value, bool)

func (e *engine) shrinkRow(ctx context.Context, fam *family, start *row, budget int, try func(*row) attempt) (*row, Shrink) {
	cur := start
	tried := map[string]bool{cur.key: true}
	s := Shrink{Result: ShrinkMinimal}
	pass := func(moves []rowMove) (improved bool, done bool) {
		for _, move := range moves {
			next := move(cur.vals)
			for k := 0; ; k++ {
				vals, ok := next(k)
				if !ok {
					break
				}
				if vals == nil || slices.EqualFunc(vals, cur.vals, value.same) {
					continue
				}
				cand, err := e.build(fam, cur.id, cur.seed, vals)
				if err != nil {
					s.Result, s.Reason = ShrinkStopped, err.Error()
					return improved, true
				}
				if tried[cand.key] {
					continue
				}
				tried[cand.key] = true
				if s.Attempts >= budget {
					s.Result = ShrinkBudgetSpent
					return improved, true
				}
				if why := e.haltReason(ctx); why != "" {
					s.Result, s.Reason = ShrinkStopped, why
					return improved, true
				}
				t := try(cand)
				if !t.counted {
					continue
				}
				s.Attempts++
				if t.stop != "" {
					s.Result, s.Reason = ShrinkStopped, t.stop
					return improved, true
				}
				if t.keep {
					cur, improved = cand, true
					next = move(cur.vals)
					k--
				}
				if why := e.haltReason(ctx); why != "" {
					s.Result, s.Reason = ShrinkStopped, why
					return improved, true
				}
			}
		}
		return improved, false
	}
	if _, done := pass(fam.simplest()); done {
		return cur, s
	}
	moves := fam.moves()
	for {
		if improved, done := pass(moves); done || !improved {
			return cur, s
		}
	}
}

func (f *family) simplest() []rowMove {
	var out []rowMove
	for ci, col := range f.cols {
		if col.file != nil {
			continue
		}
		move := f.columnMove(ci)
		out = append(out, func(cur []value) func(k int) ([]value, bool) {
			next := move(cur)
			return func(k int) ([]value, bool) {
				if k > 0 {
					return nil, false
				}
				return next(0)
			}
		})
	}
	return out
}

func (f *family) moves() []rowMove {
	var out []rowMove
	for ci := range f.cols {
		out = append(out, f.columnMove(ci))
		out = append(out, f.tradeMoves(ci)...)
	}
	return out
}

func (f *family) columnMove(ci int) rowMove {
	col := f.cols[ci]
	return func(cur []value) func(k int) ([]value, bool) {
		next := col.candidates(cur[ci])
		return func(k int) ([]value, bool) {
			v, ok := next(k)
			if !ok || col.file != nil && (v.file == nil || v.file.problem != "") {
				return nil, ok
			}
			vals := slices.Clone(cur)
			vals[ci] = v
			return vals, true
		}
	}
}

func (f *family) tradeMoves(i int) []rowMove {
	simpler := f.cols[i]
	if simpler.dom.Int == nil {
		return nil
	}
	var out []rowMove
	for j := i + 1; j < len(f.cols); j++ {
		if d := f.cols[j].dom.Int; d != nil {
			out = append(out, func(cur []value) func(k int) ([]value, bool) {
				far := *d.Max
				if cur[j].num < nearestZero(*d.Min, *d.Max) {
					far = *d.Min
				}
				next := simpler.candidates(cur[i])
				return func(k int) ([]value, bool) {
					v, ok := next(k)
					if !ok {
						return nil, false
					}
					vals := slices.Clone(cur)
					vals[i], vals[j] = v, value{num: far}
					return vals, true
				}
			})
		}
	}
	return out
}

func (e *engine) rowFrom(r *tableRef, id string, saved Row) (*row, error) {
	var doc yaml.Node
	if err := yaml.Unmarshal([]byte(saved.Row), &doc); err != nil {
		return nil, fmt.Errorf("its row doesn't parse: %v", err)
	}
	if len(doc.Content) != 1 || doc.Content[0].Kind != yaml.SequenceNode {
		return nil, errors.New("its row isn't a list of cells")
	}
	n := doc.Content[0]
	if len(n.Content) != len(r.table.Columns) {
		return nil, fmt.Errorf("its row has %s, but table %s has %s", plural.Count(len(n.Content), "cell"), r.table.ID, plural.Count(len(r.table.Columns), "column"))
	}
	if first := n.Content[0]; first.Kind != yaml.ScalarNode || first.Value != id {
		return nil, fmt.Errorf("its row's first cell isn't the case id %s", id)
	}
	bound, err := e.bindRow(r.table.ID, id, saved)
	if err != nil {
		return nil, err
	}
	rw := &row{id: id, node: copyNode(n), files: bound.Files}
	rw.node.Style = yaml.FlowStyle
	if rw.text, err = flow(rw.node); err != nil {
		return nil, fmt.Errorf("its row: %w", err)
	}
	return rw, nil
}

func (e *engine) replayRow(ce Counterexample, input string, saved Row) ReplayRun {
	out := ReplayRun{Input: input}
	r, err := e.ref(ce.Table)
	if err == nil {
		var rw *row
		if rw, err = e.rowFrom(r, ce.Case, saved); err == nil {
			if why := e.capturedInRow(r, rw, ce.Invariant, ce.Assertion); why != "" {
				out.Status, out.Reason = ReplayDiscarded, why
				return out
			}
			res := e.runRows(e.wall, r, []*row{rw})[rw.id]
			saved := Failure{Invariant: ce.Invariant, Assertion: ce.Assertion}
			saved.shapes = &e.shapes
			e.shapes.learn(assertionsOf(e.saved(saved, ce.Others)), assertionsOf(res.fails))
			same, reproduced := amongFailures(res.fails, saved)
			other := cmp.Or(otherMessage(ce.Assertion, assertionsOf(res.fails)), notJudged(ce.Invariant, ce.Assertion, res.unjudged))
			switch {
			case reproduced:
				out.Status, out.Assertion = Reproduces, &same.Assertion
			case other != "":
				out.Status, out.Assertion, out.Reason = ReplayDiscarded, &res.fails[0].Assertion, other
			case res.status == rowFailed:
				out.Status, out.Assertion, out.Reason = DoesNotReproduce, &res.fails[0].Assertion, "another assertion failed"
			case res.status == rowPassed:
				out.Status = DoesNotReproduce
			default:
				out.Status, out.Reason = ReplayDiscarded, res.reason
			}
			return out
		}
	}
	out.Status, out.Reason = ReplayDiscarded, err.Error()
	return out
}

func (e *engine) saved(shown Failure, others []Failure) []Failure {
	out := append([]Failure{shown}, others...)
	for i := range out {
		out[i].shapes = &e.shapes
	}
	return out
}

type promotedFile struct {
	Specification string            `yaml:"specification"`
	Table         string            `yaml:"table"`
	Rows          []yaml.Node       `yaml:"rows"`
	Files         map[string]string `yaml:"files,omitempty"`
}

func (e *engine) promoteRow(ce Counterexample, input string) Promoted {
	pr := Promoted{Key: KeyCases, Table: ce.Table, Case: ce.Case, Input: input}
	if err := e.writePromoted(ce, &pr); err != nil {
		pr.Rerun, pr.Reason = ReplayDiscarded, err.Error()
		return pr
	}
	res := e.rerunPromoted(ce, pr.File)
	pr.Rerun, pr.Reason = res.Status, res.Reason
	return pr
}

func (e *engine) writePromoted(ce Counterexample, pr *Promoted) error {
	var doc yaml.Node
	if err := yaml.Unmarshal([]byte(ce.Shrunk.Row), &doc); err != nil || len(doc.Content) != 1 {
		return fmt.Errorf("the row doesn't parse: %v", err)
	}
	file, err := e.promotePath(ce.Case + ".yaml")
	if err != nil {
		return err
	}
	pr.File = file
	pf := promotedFile{Specification: ce.Specification, Table: ce.Table, Rows: []yaml.Node{*doc.Content[0]}}
	for _, fl := range ce.Shrunk.Files {
		name := ce.Case + "-" + fl.Column + path.Ext(fl.Path)
		at, err := e.promotePath(name)
		if err != nil {
			return err
		}
		if err := writeNew(at, []byte(fl.Content)); err != nil {
			return err
		}
		if pf.Files == nil {
			pf.Files = map[string]string{}
		}
		pf.Files[fl.Path] = name
		pr.Copy = append(pr.Copy, "copy "+at+" to "+e.root+"/"+fl.Path)
	}
	data, err := encodeYAML(pf)
	if err != nil {
		return err
	}
	return writeNew(file, data)
}

func encodeYAML(v any) ([]byte, error) {
	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	if err := enc.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func writeNew(p string, data []byte) error {
	f, err := os.OpenFile(p, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	if _, err := f.Write(data); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}

func (e *engine) rerunPromoted(ce Counterexample, file string) ReplayRun {
	saved, err := readPromoted(ce.Table, file)
	if err != nil {
		return ReplayRun{Input: inputPromoted, Status: ReplayDiscarded, Reason: err.Error()}
	}
	return e.replayRow(ce, inputPromoted, saved)
}

func readPromoted(table, file string) (Row, error) {
	data, err := os.ReadFile(file)
	if err != nil {
		return Row{}, err
	}
	var pf promotedFile
	if err := yaml.Unmarshal(data, &pf); err != nil {
		return Row{}, errors.New("the promoted file doesn't parse: " + err.Error())
	}
	if len(pf.Rows) != 1 || pf.Table != table {
		return Row{}, errors.New("the promoted file doesn't hold one row of table " + table)
	}
	text, err := flow(&pf.Rows[0])
	if err != nil {
		return Row{}, fmt.Errorf("the promoted file's row: %w", err)
	}
	saved := Row{Row: text}
	for p, name := range pf.Files {
		if name != filepath.Base(name) {
			return Row{}, fmt.Errorf("the promoted file names %q, which isn't a file beside it", name)
		}
		content, err := os.ReadFile(filepath.Join(filepath.Dir(file), name))
		if err != nil {
			return Row{}, err
		}
		saved.Files = append(saved.Files, File{Path: p, Content: string(content)})
	}
	return saved, nil
}

type keyResult struct {
	summary      string
	found        int
	inconclusive []string
}

func (o *Outcome) finish(p Plan) {
	if o.refused != 0 {
		o.Complete, o.ExitCode, o.Summary = false, o.refused, "no part ran: "+o.Stopped
		return
	}
	if !o.begun && o.Stopped != "" {
		o.Complete, o.ExitCode, o.Summary, o.Inconclusive = false, runner.ExitError, "no part ran: "+o.Stopped, []string{o.Stopped}
		return
	}
	if p.replaying() {
		o.finishReplay(p)
	} else {
		o.finishRun(p)
	}
	if o.violated {
		o.Complete, o.ExitCode, o.Summary = false, runner.ExitIntegrity, "no result counts: "+o.Stopped
	}
}

func (o *Outcome) finishRun(p Plan) {
	seeds := make([]string, len(o.Seeds))
	for i, s := range o.Seeds {
		seeds[i] = strconv.FormatInt(s, 10)
	}
	c := p.Campaign
	found := 0
	var parts []string
	for _, k := range []keyResult{o.casesResult(c, seeds), o.checkpointsResult(c), o.implicationsResult(c), o.sequencesResult(c, seeds),
		o.Faults.result(), o.Expectations.result(), o.Differential.result(c), o.catalogueResult()} {
		if k.summary == "" {
			continue
		}
		parts = append(parts, k.summary)
		found += k.found
		o.Inconclusive = append(o.Inconclusive, k.inconclusive...)
	}
	if o.Truncated != "" {
		o.Inconclusive = append(o.Inconclusive, o.Truncated)
	}
	if o.Stopped != "" {
		o.Inconclusive = append(o.Inconclusive, o.Stopped)
	}
	if o.dirty != "" {
		o.Inconclusive = append(o.Inconclusive, leftDirty+o.dirty)
	}
	o.Complete = o.Stopped == "" && o.Truncated == "" && o.dirty == ""
	o.Summary = strings.Join(parts, "; ")
	if len(parts) == 0 && len(o.Inconclusive) > 0 {
		o.Summary = "no part ran: " + o.Inconclusive[0]
	}
	switch {
	case found > 0:
		o.ExitCode = 1
	case len(o.Inconclusive) > 0:
		o.ExitCode = 2
	}
}

func (o *Outcome) casesResult(c *model.Discovery, seeds []string) keyResult {
	if len(c.Cases) == 0 {
		return keyResult{}
	}
	k := keyResult{found: len(o.Counterexamples)}
	var ran []searched
	for _, f := range o.Families {
		o.Executed += f.Executed
		if f.MaxDiscard != nil && float64(f.Discarded) > *f.MaxDiscard*float64(f.Generated-f.Duplicate) {
			k.inconclusive = append(k.inconclusive, fmt.Sprintf("table %s: %d of the %d distinct generated cases were discarded, more than max_discard %v allows", f.Table, f.Discarded, f.Generated-f.Duplicate, *f.MaxDiscard))
		}
		if f.Unjudged > 0 {
			k.inconclusive = append(k.inconclusive, fmt.Sprintf("table %s: %d of the %s %s; %s", f.Table, f.Unjudged, plural.Count(f.Generated-f.Duplicate, "distinct generated case"), firstUnjudged(f.UnjudgedCases), runUnjudgedRow))
		}
		ran = append(ran, searched{name: "table " + f.Table, Search: f.Search})
		if f.Possible > 0 && f.Executed == 0 {
			k.inconclusive = append(k.inconclusive, fmt.Sprintf("table %s: no possible case ran to a pass or a failure", f.Table))
		}
		for _, sc := range f.Seeds {
			if sc.Executed == 0 {
				k.inconclusive = append(k.inconclusive, fmt.Sprintf("table %s, seed %d: no generated case ran to a pass or a failure", f.Table, sc.Seed))
			}
		}
		for _, rq := range f.Required {
			if !rq.Exercised {
				k.inconclusive = append(k.inconclusive, fmt.Sprintf("table %s: required class %s wasn't exercised by any generated case that ran", f.Table, rq.Class))
			}
		}
	}
	if k.found > 0 {
		k.summary = fmt.Sprintf("found %s in %s that ran, %s", plural.Count(k.found, "counterexample"), plural.Count(o.Executed, "generated case"), searchedFrom(ran, rowsUnit, seeds))
	} else {
		k.summary = fmt.Sprintf("found no counterexample in %s that ran, %s", plural.Count(o.Executed, "generated case"), searchedFrom(ran, rowsUnit, seeds))
	}
	return k
}
