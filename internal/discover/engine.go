package discover

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"go.yaml.in/yaml/v3"

	"proctor/internal/integrity"
	"proctor/internal/lifecycle"
	"proctor/internal/model"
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
	Replay      []Counterexample
	ReplaySeqs  []SequenceCounterexample
	ReplayFrom  string
	Promote     string
	Run         RunFunc
	Describe    func(runner.Assertion) string
	Progress    func(string)

	ReplayFaults      []FaultRun
	ReplayDifferences []Difference
	Reference         *Reference
	Select            func(path string, fact any) (any, bool, error)
	Equal             func(a, b any) bool
	Show              func(v any) string
}

const (
	rowPassed    = "passed"
	rowFailed    = "failed"
	rowDiscarded = "discarded"
	rowNotRun    = "not_run"
	batchSize    = 25
	copyLabel    = "discover"
	filePrefix   = "discover-"
)

type rowResult struct {
	status    string
	reason    string
	sig       Assertion
	refused   bool
	invariant bool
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
}

type row struct {
	id    string
	seed  int64
	vals  []value
	node  *yaml.Node
	files []File
	hits  []string
	key   string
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
	ran       []*ranRows
	reference *side
}

type RunFunc func(ctx context.Context, dir string, env map[string]string, rep *integrity.Report, specs []runner.SpecFile, derived bool) (*runner.Outcome, error)

func (p Plan) replaying() bool {
	return len(p.Replay) > 0 || len(p.ReplaySeqs) > 0 || len(p.ReplayFaults) > 0 || len(p.ReplayDifferences) > 0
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
		if wall, err = time.ParseDuration(b.Wall); err != nil {
			return nil, fmt.Errorf("budget.wall: %v", err)
		}
		budget = &Budget{Cases: *b.Cases, Wall: b.Wall, Shrink: *b.Shrink}
	}
	if c.Differential != nil && (!p.replaying() || len(p.ReplayDifferences) > 0) && (p.Reference == nil || p.Select == nil || p.Equal == nil || p.Show == nil) {
		return nil, errors.New("the campaign has differential, but proctor discover started no reference instance for it")
	}
	id, err := campaignHash(c)
	if err != nil {
		return nil, err
	}
	src, err := workcopy.Snapshot(p.RepoDir, p.Files)
	if err != nil {
		return nil, err
	}
	out := &Outcome{Generator: Generator{Version: GeneratorVersion, Campaign: id}, Seeds: append([]int64{}, c.Seeds...), Families: []Family{}, Counterexamples: []Counterexample{},
		Budget: budget, Logs: p.Copy.LogDir}
	if !p.replaying() {
		out.Catalogue = newCatalogue(c.Catalogue)
	}
	defer func() {
		if err := workcopy.RemoveTree(src); err != nil {
			out.Leftovers = append(out.Leftovers, src)
		}
	}()
	if p.Prepare != "" {
		out.Prepare = p.Copy.Prepare(ctx, p.Prepare, p.PrepareLock, p.RepoDir, p.SharedDir)
		if !out.Prepare.OK() {
			out.Stopped = "the prepare script " + out.Prepare.Problem() + "; see " + out.Prepare.Log
			out.finish(p)
			return out, nil
		}
	}
	cp := p.Copy.Start(ctx, src, copyLabel, func(string) []string { return nil }, nil, func(ctx context.Context, dir string, env map[string]string) {
		e := &engine{p: &p, out: out, dir: dir, env: env, tables: map[string]*tableRef{}, src: src}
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

func campaignHash(c *model.Discovery) (string, error) {
	data, err := yaml.Marshal(struct {
		Version   int                    `yaml:"version"`
		Seeds     []int64                `yaml:"seeds"`
		Budget    *model.DiscoveryBudget `yaml:"budget"`
		Cases     []model.CaseFamily     `yaml:"cases"`
		Sequences []model.Sequence       `yaml:"sequences,omitempty"`
	}{c.Version, c.Seeds, c.Budget, c.Cases, c.Sequences})
	if err != nil {
		return "", fmt.Errorf("the campaign can't be read back: %v", err)
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:]), nil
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
	if e.p.replaying() {
		e.replay()
		e.replaySequences(ctx)
		e.replayFaults()
		e.replayDifferential(ctx)
	} else {
		e.imp = newImplications(e.p.Campaign.Implications)
		e.catalogue()
		e.checkpoints(ctx)
		e.implicationRuns(ctx)
		e.sequences(ctx)
		e.generate(ctx)
		e.runFaults()
		e.runDifferential(ctx)
		if e.imp != nil {
			e.imp.report(e.out)
		}
	}
	e.promote()
	e.promoteSequences(ctx)
	e.promoteFaults()
	e.promoteDifferential(ctx)
	if ctx.Err() != nil && e.stop == "" {
		e.stop = "the run was interrupted (SIGINT or SIGTERM)"
	}
}

func (e *engine) note(format string, args ...any) {
	if e.p.Progress != nil {
		e.p.Progress(fmt.Sprintf(format, args...))
	}
}

func (e *engine) ref(table string) (*tableRef, error) {
	r := e.tables[table]
	if r == nil {
		return nil, fmt.Errorf("no listed specification has a table %s", table)
	}
	if r.raw == nil {
		data, err := os.ReadFile(filepath.Join(e.dir, filepath.FromSlash(r.spec)))
		if err != nil {
			return nil, err
		}
		r.raw = data
		r.keys = map[string]bool{}
		for i := range r.table.Rows {
			if n := &r.table.Rows[i]; n.Kind == yaml.SequenceNode && len(n.Content) > 1 {
				r.keys[cellsKey(n.Content[1:], nil)] = true
			}
		}
		if rep := e.loadSpec(r, nil); rep.ExitCode() != 0 {
			return nil, fmt.Errorf("%s doesn't pass proctor validate once rewritten to take generated rows: %s", r.spec, firstFinding(rep))
		}
	}
	return r, nil
}

type overlay struct {
	integrity.WorkTreeSource
	files map[string][]byte
}

func (o overlay) ReadFile(p string) ([]byte, bool, error) {
	if data, ok := o.files[p]; ok {
		return data, true, nil
	}
	return o.WorkTreeSource.ReadFile(p)
}

func (e *engine) load(files map[string][]byte) *integrity.Report {
	return integrity.Load(overlay{Root: e.dir, files: files}, e.p.ConfigPath)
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

func flow(n *yaml.Node) string {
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
		return "<" + err.Error() + ">"
	}
	return strings.TrimSuffix(string(data), "\n")
}

func cellsKey(cells []*yaml.Node, files map[int][]byte) string {
	parts := make([]string, len(cells))
	for i, c := range cells {
		if data, ok := files[i]; ok {
			sum := sha256.Sum256(data)
			parts[i] = "file:" + hex.EncodeToString(sum[:])
			continue
		}
		parts[i] = c.Tag + ":" + flow(c)
	}
	return strings.Join(parts, "\x00")
}

func (e *engine) runRows(ctx context.Context, r *tableRef, rows []*row) map[string]rowResult {
	res := map[string]rowResult{}
	e.runSet(ctx, r, rows, res)
	return res
}

func (e *engine) runSet(ctx context.Context, r *tableRef, rows []*row, res map[string]rowResult) {
	if len(rows) == 0 {
		return
	}
	var ready []*row
	for _, rw := range rows {
		if rw.bad != "" {
			res[rw.id] = rowResult{status: rowDiscarded, reason: rw.bad}
			continue
		}
		ready = append(ready, rw)
	}
	rows = ready
	if len(rows) == 0 {
		return
	}
	if e.stop != "" || ctx.Err() != nil {
		for _, rw := range rows {
			res[rw.id] = rowResult{status: rowNotRun, reason: e.notRunReason()}
		}
		return
	}
	split := func() {
		h := len(rows) / 2
		e.runSet(ctx, r, rows[:h], res)
		e.runSet(ctx, r, rows[h:], res)
	}
	rep := e.loadSpec(r, rows)
	if rep.ExitCode() != 0 {
		if len(rows) > 1 {
			split()
			return
		}
		res[rows[0].id] = rowResult{status: rowDiscarded, refused: true, reason: "refused by proctor validate: " + firstFinding(rep)}
		return
	}
	ids := map[string]bool{}
	for _, rw := range rows {
		ids[rw.id] = true
	}
	var specs []runner.SpecFile
	for _, sf := range rep.Specs {
		if sf.Path != r.spec {
			continue
		}
		cp := *sf.Spec
		cp.Scenarios = nil
		for _, sc := range sf.Spec.Scenarios {
			if ids[sc.ID] {
				cp.Scenarios = append(cp.Scenarios, sc)
			}
		}
		specs = append(specs, runner.SpecFile{Path: sf.Path, Spec: &cp})
	}
	byID := map[string]*row{}
	for _, rw := range rows {
		byID[rw.id] = rw
	}
	run, err := e.run(ctx, rep, specs, false, byID)
	if err != nil {
		if se, ok := errors.AsType[*runner.SetupError](err); ok && (se.ExitCode == runner.ExitInvalid || se.ExitCode == runner.ExitIntegrity) {
			if len(rows) > 1 {
				split()
				return
			}
			res[rows[0].id] = rowResult{status: rowDiscarded, refused: true, reason: "refused by the drivers' checks: " + strings.Join(se.Msgs, "; ")}
			return
		}
		e.stop = "the generated cases couldn't run: " + err.Error()
		for _, rw := range rows {
			res[rw.id] = rowResult{status: rowNotRun, reason: e.stop}
		}
		return
	}
	for _, sc := range run.Scenarios {
		if ids[sc.ID] {
			res[sc.ID] = e.judge(sc)
		}
	}
	for _, rw := range rows {
		if _, ok := res[rw.id]; !ok {
			res[rw.id] = rowResult{status: rowDiscarded, reason: "the run reported no result for it"}
		}
	}
}

func (e *engine) notRunReason() string {
	if e.stop != "" {
		return e.stop
	}
	if errors.Is(e.wall.Err(), context.DeadlineExceeded) {
		return "budget.wall ran out"
	}
	return "the run was interrupted"
}

func (e *engine) judge(sc runner.ScenarioResult) rowResult {
	if len(sc.InvariantErrors) > 0 {
		st := sc.InvariantErrors[0]
		return rowResult{status: rowDiscarded, invariant: true, reason: strings.TrimSpace("an environment invariant errored after it: " + st.ID + " " + st.Reason + " " + st.Message)}
	}
	switch sc.Result {
	case runner.Pass:
		return rowResult{status: rowPassed}
	case runner.Fail:
		if sc.Cleanup == runner.Fail || sc.Cleanup == runner.Error {
			return rowResult{status: rowDiscarded, reason: "its cleanup step " + sc.CleanupFailure + " didn't pass, so the failure isn't counted"}
		}
		for _, st := range sc.Steps {
			if st.Phase != runner.PhaseVerification || st.Result != runner.Fail {
				continue
			}
			for _, a := range st.Assertions {
				if a.Result != runner.Fail {
					continue
				}
				return rowResult{status: rowFailed, sig: Assertion{Step: st.ID, Kind: a.Kind, Target: a.Target, Message: e.describe(a)}}
			}
		}
		return rowResult{status: rowDiscarded, reason: strings.TrimSpace("it failed without a failing assertion of a step: " + sc.Reason + " " + sc.Message)}
	}
	if sc.Reason == runner.ReasonAborted && e.wall.Err() != nil {
		return rowResult{status: rowNotRun, reason: e.notRunReason()}
	}
	reason, msg := strings.TrimSpace(string(sc.Result)+" "+sc.Reason), sc.Message
	for _, st := range sc.Steps {
		if st.Result == runner.Fail || st.Result == runner.Error {
			reason += " at " + st.Phase + " step " + st.ID
			if msg == "" {
				msg = st.Message
			}
			for _, a := range st.Assertions {
				if msg == "" && a.Result == runner.Fail {
					msg = strings.TrimSpace(a.Kind + " " + a.Target + ": " + e.describe(a))
				}
			}
			break
		}
	}
	if msg != "" {
		reason += ": " + msg
	}
	return rowResult{status: rowDiscarded, reason: reason}
}

func (e *engine) describe(a runner.Assertion) string {
	if e.p.Describe != nil {
		return e.p.Describe(a)
	}
	return a.Message
}

func (e *engine) families() ([]*family, error) {
	var out []*family
	for _, cf := range e.p.Campaign.Cases {
		r, err := e.ref(cf.Table)
		if err != nil {
			return nil, err
		}
		f := &family{ref: r, cfg: cf, seen: map[string]bool{}, exercised: map[string]bool{},
			rep: &Family{Table: cf.Table, Specification: r.spec, Seeds: []SeedCounts{}, MaxDiscard: cf.MaxDiscard, Exercised: []string{}}}
		for _, name := range r.table.Columns[1:] {
			col := &column{name: name, dom: cf.Domains[name]}
			if d := col.dom.File; d != nil {
				data, err := os.ReadFile(filepath.Join(e.dir, filepath.FromSlash(e.root+"/"+d.From)))
				if err != nil {
					return nil, fmt.Errorf("table %s column %s: %v", cf.Table, name, err)
				}
				col.file = &fileSource{from: d.From, data: data}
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
	var found []*found
	for _, seed := range c.Seeds {
		next := 0
		for fi, f := range fams {
			n := total / len(fams)
			if fi < total%len(fams) {
				n++
			}
			sc := SeedCounts{Seed: seed, Requested: n}
			g := newGen(seed, f.cfg.Table)
			targets := make([][]func(*gen) value, len(f.cols))
			for i, col := range f.cols {
				targets[i] = col.targets(g)
			}
			made := 0
			for made < n && e.stop == "" && ctx.Err() == nil && e.wall.Err() == nil {
				var batch []*row
				for made < n && len(batch) < batchSize {
					vals := make([]value, len(f.cols))
					for i, col := range f.cols {
						if made < len(targets[i]) {
							vals[i] = targets[i][made](g)
						} else {
							vals[i] = col.random(g)
						}
					}
					made++
					next++
					sc.Generated++
					rw := e.build(f, fmt.Sprintf("gen-%d-%d", seed, next), seed, vals)
					if f.seen[rw.key] || f.ref.keys[rw.key] {
						sc.Duplicate++
						continue
					}
					f.seen[rw.key] = true
					batch = append(batch, rw)
				}
				began := time.Now()
				res := e.runRows(e.wall, f.ref, batch)
				var passed, failed, discarded, notRun int
				for _, rw := range batch {
					r := res[rw.id]
					switch r.status {
					case rowPassed, rowFailed:
						for _, h := range rw.hits {
							f.exercised[h] = true
						}
						if r.status == rowPassed {
							passed++
						} else {
							failed++
							found = e.caught(found, f, rw, r.sig)
						}
					case rowDiscarded:
						discarded++
						f.rep.Discards = append(f.rep.Discards, Discard{Case: rw.id, Reason: r.reason})
					default:
						notRun++
					}
				}
				e.keepRan(f, batch, res)
				sc.Passed += passed
				sc.Failed += failed
				sc.Executed += passed + failed
				sc.Discarded += discarded
				sc.NotRun += notRun
				e.note("seed %d table %s: %d cases: %d passed, %d failed, %d discarded, %d not run (%.1fs)", seed, f.cfg.Table, len(batch), passed, failed, discarded, notRun, time.Since(began).Seconds())
			}
			if made < n || sc.NotRun > 0 {
				e.cut = true
			}
			f.rep.Seeds = append(f.rep.Seeds, sc)
		}
	}
	if e.cut && ctx.Err() == nil && e.stop == "" {
		e.out.Truncated = "budget.wall (" + c.Budget.Wall + ") ran out before every requested case ran"
	}
	for _, fd := range found {
		e.shrinkOne(ctx, fd)
	}
	for _, f := range fams {
		e.out.Families = append(e.out.Families, f.summary())
	}
}

type found struct {
	fam *family
	row *row
	sig Assertion
	at  int
}

func (e *engine) caught(list []*found, f *family, rw *row, sig Assertion) []*found {
	for _, fd := range list {
		if fd.fam == f && fd.sig.same(sig) {
			ce := &e.out.Counterexamples[fd.at]
			ce.Also = append(ce.Also, rw.id)
			return list
		}
	}
	e.out.Counterexamples = append(e.out.Counterexamples, Counterexample{Table: f.cfg.Table, Specification: f.ref.spec, Seed: rw.seed, Case: rw.id, Assertion: sig,
		Original: rw.report(), Shrunk: rw.report()})
	return append(list, &found{fam: f, row: rw, sig: sig, at: len(e.out.Counterexamples) - 1})
}

func (r *row) report() Row {
	return Row{Row: flow(r.node), Files: r.files}
}

func (e *engine) build(f *family, id string, seed int64, vals []value) *row {
	rw := &row{id: id, seed: seed, vals: vals, node: &yaml.Node{Kind: yaml.SequenceNode, Style: yaml.FlowStyle}}
	rw.node.Content = append(rw.node.Content, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: id})
	contents := map[int][]byte{}
	for i, col := range f.cols {
		v := vals[i]
		p := ""
		if col.file != nil {
			if v.file == nil || v.file.problem != "" {
				rw.bad = "column " + col.name + ": the file couldn't be built from " + col.file.from
				if v.file != nil {
					rw.bad += ": " + v.file.problem
				}
				rw.node.Content = append(rw.node.Content, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: ""})
				continue
			}
			ext := path.Ext(col.file.from)
			p = path.Join(path.Dir(col.file.from), filePrefix+id+"-"+col.name+ext)
			if err := os.WriteFile(filepath.Join(e.dir, filepath.FromSlash(e.root+"/"+p)), v.file.content, 0o644); err != nil {
				rw.bad = "column " + col.name + ": " + err.Error()
			}
			var edits []string
			for _, ed := range v.file.edits {
				edits = append(edits, ed.String())
			}
			rw.files = append(rw.files, File{Column: col.name, Path: p, Edits: edits, Content: string(v.file.content)})
			contents[i] = v.file.content
		}
		rw.node.Content = append(rw.node.Content, col.cell(v, p))
		rw.hits = append(rw.hits, col.hits(v)...)
	}
	rw.key = cellsKey(rw.node.Content[1:], contents)
	return rw
}

func (f *family) summary() Family {
	out := *f.rep
	for _, sc := range out.Seeds {
		out.Requested += sc.Requested
		out.Generated += sc.Generated
		out.Duplicate += sc.Duplicate
		out.Discarded += sc.Discarded
		out.Executed += sc.Executed
		out.Passed += sc.Passed
		out.Failed += sc.Failed
		out.NotRun += sc.NotRun
	}
	for _, col := range f.cols {
		for _, cl := range col.dom.Classes(col.name) {
			if f.classHit(col, cl) {
				out.Exercised = append(out.Exercised, cl)
			}
		}
	}
	for _, req := range f.cfg.Required {
		out.Required = append(out.Required, Required{Class: req, Exercised: slices.Contains(out.Exercised, req)})
	}
	return out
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

func (e *engine) shrinkOne(ctx context.Context, fd *found) {
	ce := &e.out.Counterexamples[fd.at]
	cur, s := e.shrinkRow(ctx, fd.fam, fd.row, func(cand *row) attempt {
		r := e.runRows(e.wall, fd.fam.ref, []*row{cand})[cand.id]
		if r.refused || cand.bad != "" {
			return attempt{}
		}
		if r.invariant {
			return attempt{counted: true, stop: r.reason}
		}
		return attempt{counted: true, keep: r.status == rowFailed && r.sig.same(fd.sig)}
	})
	e.build(fd.fam, cur.id, cur.seed, cur.vals)
	ce.Shrunk, ce.Shrink = cur.report(), s
	e.note("shrank %s %s: %s after %d runs", ce.Table, ce.Case, s.Result, s.Attempts)
}

type attempt struct {
	counted bool
	keep    bool
	stop    string
}

func (e *engine) shrinkRow(ctx context.Context, fam *family, start *row, try func(*row) attempt) (*row, Shrink) {
	budget := *e.p.Campaign.Budget.Shrink
	cur := start
	tried := map[string]bool{cur.key: true}
	s := Shrink{Result: ShrinkMinimal}
	for {
		improved := false
		for ci, col := range fam.cols {
			next := col.candidates(cur.vals[ci])
			for k := 0; ; k++ {
				v, ok := next(k)
				if !ok {
					break
				}
				if col.file != nil && (v.file == nil || v.file.problem != "") {
					continue
				}
				vals := slices.Clone(cur.vals)
				vals[ci] = v
				cand := e.build(fam, cur.id, cur.seed, vals)
				if tried[cand.key] {
					continue
				}
				tried[cand.key] = true
				switch {
				case s.Attempts >= budget:
					s.Result = ShrinkBudgetSpent
					return cur, s
				case ctx.Err() != nil:
					s.Result, s.Reason = ShrinkStopped, "the run was interrupted"
					return cur, s
				case e.wall.Err() != nil:
					s.Result, s.Reason = ShrinkStopped, "budget.wall ran out"
					return cur, s
				}
				t := try(cand)
				if !t.counted {
					continue
				}
				s.Attempts++
				if t.stop != "" {
					s.Result, s.Reason = ShrinkStopped, t.stop
					return cur, s
				}
				if t.keep {
					cur, improved = cand, true
					next = col.candidates(cur.vals[ci])
					k = -1
				}
				if e.stop != "" {
					s.Result, s.Reason = ShrinkStopped, e.stop
					return cur, s
				}
			}
		}
		if !improved {
			return cur, s
		}
	}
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
		return nil, fmt.Errorf("its row has %d cells, but table %s has %d columns", len(n.Content), r.table.ID, len(r.table.Columns))
	}
	if first := n.Content[0]; first.Kind != yaml.ScalarNode || first.Value != id {
		return nil, fmt.Errorf("its row's first cell isn't the case id %s", id)
	}
	rw := &row{id: id, node: copyNode(n), files: saved.Files}
	rw.node.Style = yaml.FlowStyle
	for _, fl := range saved.Files {
		if err := e.writeSaved(fl.Path, []byte(fl.Content)); err != nil {
			return nil, err
		}
	}
	return rw, nil
}

func (e *engine) writeSaved(p string, content []byte) error {
	if !strings.HasPrefix(p, "environments/") || path.Clean(p) != p || strings.Contains(p, "\\") {
		return fmt.Errorf("file %q isn't a clean path under environments/ in %s", p, e.root)
	}
	full := filepath.Join(e.dir, filepath.FromSlash(e.root+"/"+p))
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		return err
	}
	return os.WriteFile(full, content, 0o644)
}

func (e *engine) replayOne(ce Counterexample, which string, saved Row) Replayed {
	out := Replayed{Table: ce.Table, Case: ce.Case, Row: which}
	r, err := e.ref(ce.Table)
	if err == nil {
		var rw *row
		if rw, err = e.rowFrom(r, ce.Case, saved); err == nil {
			res := e.runRows(e.wall, r, []*row{rw})[rw.id]
			switch {
			case res.status == rowFailed && res.sig.same(ce.Assertion):
				out.Status, out.Assertion = Reproduces, &res.sig
			case res.status == rowFailed:
				out.Status, out.Assertion, out.Reason = DoesNotReproduce, &res.sig, "another assertion failed"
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

func (e *engine) replay() {
	for _, ce := range e.p.Replay {
		e.out.Replayed = append(e.out.Replayed, e.replayOne(ce, "original", ce.Original))
		rp := e.replayOne(ce, "shrunk", ce.Shrunk)
		e.out.Replayed = append(e.out.Replayed, rp)
		e.note("replayed %s %s: original %s, shrunk %s", ce.Table, ce.Case, e.out.Replayed[len(e.out.Replayed)-2].Status, rp.Status)
		if rp.Status == Reproduces {
			e.out.Counterexamples = append(e.out.Counterexamples, ce)
		}
	}
}

type promotedFile struct {
	Specification string            `yaml:"specification"`
	Table         string            `yaml:"table"`
	Rows          []yaml.Node       `yaml:"rows"`
	Files         map[string]string `yaml:"files,omitempty"`
}

func (e *engine) promote() {
	if e.p.Promote == "" {
		return
	}
	for _, ce := range e.out.Counterexamples {
		pr := Promoted{Table: ce.Table, Case: ce.Case, File: filepath.Join(e.p.Promote, ce.Case+".yaml")}
		if err := e.writePromoted(ce, &pr); err != nil {
			pr.Rerun, pr.Reason = ReplayDiscarded, err.Error()
		} else {
			res := e.rerunPromoted(ce, pr.File)
			pr.Rerun, pr.Reason = res.Status, res.Reason
		}
		e.out.Promoted = append(e.out.Promoted, pr)
		e.note("promoted %s %s to %s; its rerun without the generator: %s", ce.Table, ce.Case, pr.File, pr.Rerun)
	}
}

func (e *engine) writePromoted(ce Counterexample, pr *Promoted) error {
	var doc yaml.Node
	if err := yaml.Unmarshal([]byte(ce.Shrunk.Row), &doc); err != nil || len(doc.Content) != 1 {
		return fmt.Errorf("the shrunk row doesn't parse: %v", err)
	}
	pf := promotedFile{Specification: ce.Specification, Table: ce.Table, Rows: []yaml.Node{*doc.Content[0]}}
	for _, fl := range ce.Shrunk.Files {
		name := ce.Case + "-" + fl.Column + path.Ext(fl.Path)
		if err := writeNew(filepath.Join(e.p.Promote, name), []byte(fl.Content)); err != nil {
			return err
		}
		if pf.Files == nil {
			pf.Files = map[string]string{}
		}
		pf.Files[fl.Path] = name
		pr.Copy = append(pr.Copy, "copy "+filepath.Join(e.p.Promote, name)+" to "+e.root+"/"+fl.Path)
	}
	data, err := encodeYAML(pf)
	if err != nil {
		return err
	}
	return writeNew(pr.File, data)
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

func (e *engine) rerunPromoted(ce Counterexample, file string) Replayed {
	saved, err := readPromoted(ce.Table, file)
	if err != nil {
		return Replayed{Status: ReplayDiscarded, Reason: err.Error()}
	}
	return e.replayOne(ce, "promoted", saved)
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
	saved := Row{Row: flow(&pf.Rows[0])}
	for p, name := range pf.Files {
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
	seeds := make([]string, len(o.Seeds))
	for i, s := range o.Seeds {
		seeds[i] = strconv.FormatInt(s, 10)
	}
	if p.replaying() {
		o.finishReplay(p)
		return
	}
	c := p.Campaign
	found := 0
	var parts []string
	for _, k := range []keyResult{o.casesResult(c, seeds), o.checkpointsResult(c), o.implicationsResult(c), o.sequencesResult(c, seeds),
		o.Faults.result(), o.Differential.result(c), o.catalogueResult()} {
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
	o.Complete = o.Stopped == "" && o.Truncated == ""
	o.Summary = strings.Join(parts, "; ")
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
	for _, f := range o.Families {
		o.Executed += f.Executed
		if f.MaxDiscard != nil && float64(f.Discarded) > *f.MaxDiscard*float64(f.Generated-f.Duplicate) {
			k.inconclusive = append(k.inconclusive, fmt.Sprintf("table %s: %d of the %d distinct generated cases were discarded, more than max_discard %v allows", f.Table, f.Discarded, f.Generated-f.Duplicate, *f.MaxDiscard))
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
		k.summary = fmt.Sprintf("found %d counterexample(s) in %d generated cases that ran, from seeds %s", k.found, o.Executed, strings.Join(seeds, ", "))
	} else {
		k.summary = fmt.Sprintf("found no counterexample in %d generated cases that ran, from seeds %s", o.Executed, strings.Join(seeds, ", "))
	}
	return k
}

func (o *Outcome) finishReplay(p Plan) {
	var parts []string
	repro, discarded := 0, 0
	part := func(n int, what string, r, d int, reproduce string) {
		if n == 0 {
			return
		}
		parts = append(parts, fmt.Sprintf("replayed %d %s from %s: %d %s", n, what, p.ReplayFrom, r, reproduce))
		repro, discarded = repro+r, discarded+d
	}
	r, d := 0, 0
	for _, rp := range o.Replayed {
		switch {
		case rp.Row == "shrunk" && rp.Status == Reproduces:
			r++
		case rp.Status == ReplayDiscarded:
			d++
		}
	}
	part(len(p.Replay), "counterexample(s)", r, d, "shrunk row(s) reproduce")
	r, d = 0, 0
	for _, rp := range o.SequenceReplayed {
		switch {
		case rp.Steps == "shrunk" && rp.Status == Reproduces:
			r++
		case rp.Status == ReplayDiscarded:
			d++
		}
	}
	part(len(p.ReplaySeqs), "sequence counterexample(s)", r, d, "shrunk sequence(s) reproduce")
	r, d = o.Faults.replayCounts()
	part(len(p.ReplayFaults), "fault counterexample(s)", r, d, "reproduce")
	r, d = o.Differential.replayCounts()
	part(len(p.ReplayDifferences), "difference(s)", r, d, "shrunk row(s) reproduce")
	o.Summary = strings.Join(parts, "; ")
	switch {
	case repro > 0:
		o.ExitCode = 1
	case discarded > 0 || o.Stopped != "":
		o.ExitCode = 2
	}
	o.Complete = o.Stopped == "" && discarded == 0
}
