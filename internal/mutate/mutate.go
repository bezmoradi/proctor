package mutate

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/bezmoradi/proctor/protocol/plural"
	"proctor/internal/lifecycle"
	"proctor/internal/model"
	"proctor/internal/runlog"
	"proctor/internal/runner"
	"proctor/internal/workcopy"
)

type Verdict string

const (
	Killed          Verdict = "killed"
	Survived        Verdict = "survived"
	KilledElsewhere Verdict = "killed_elsewhere"
	Errored         Verdict = "error"
	NotRun          Verdict = "not_run"
	Harmless        Verdict = "harmless"
	FalseAlarm      Verdict = "false_alarm"
	Passed          Verdict = "passed"
	Failed          Verdict = "failed"
)

const BaselineID = model.BaselineID

type FileHash struct {
	File   string `json:"file"`
	Before string `json:"sha256_before"`
	After  string `json:"sha256_after"`
}

type Result struct {
	ID          string           `json:"id"`
	Title       string           `json:"title,omitempty"`
	Verdict     Verdict          `json:"verdict"`
	Message     string           `json:"message,omitempty"`
	KilledBy    []model.Killer   `json:"killed_by,omitempty"`
	Harmless    bool             `json:"harmless,omitempty"`
	Edits       []model.Edit     `json:"edits,omitempty"`
	Failed      []string         `json:"failed_scenarios"`
	Failures    []Failure        `json:"failures,omitempty"`
	Errors      []string         `json:"error_scenarios,omitempty"`
	FirstError  *Failure         `json:"first_error,omitempty"`
	Files       []FileHash       `json:"files,omitempty"`
	Up          *workcopy.Script `json:"up,omitempty"`
	Down        *workcopy.Script `json:"down,omitempty"`
	LeftRunning []string         `json:"left_running,omitempty"`
	RunResult   string           `json:"run_result,omitempty"`
	Summary     *runner.Summary  `json:"summary,omitempty"`
	DurationMS  int64            `json:"duration_ms"`

	refused   bool
	unrun     bool
	infraStop string
	hide      []string
}

func (r Result) Hidden() []string { return r.hide }

const couldntRun = "the scenarios couldn't run"

func (r Result) Unquoted() (string, string) {
	message := r.Message
	if r.unrun {
		message = couldntRun + "; the report says why"
	}
	if r.FirstError == nil || r.Verdict != Errored {
		return message, ""
	}
	first := *r.FirstError
	first.Message = ""
	return message, first.Line()
}

func (o *Outcome) Clean(clean func(string) string) {
	o.Stopped = clean(o.Stopped)
	o.Baseline.clean(clean)
	for i := range o.Mutants {
		o.Mutants[i].clean(clean)
	}
}

func (r *Result) clean(clean func(string) string) {
	r.Message = clean(r.Message)
	for i := range r.Failures {
		r.Failures[i].clean(clean)
	}
	if r.FirstError != nil {
		r.FirstError.clean(clean)
	}
}

func (f *Failure) clean(clean func(string) string) {
	f.Message = clean(f.Message)
	if f.Assertion != nil {
		f.Assertion.Message = clean(f.Assertion.Message)
	}
}

type Failure struct {
	Scenario  string           `json:"scenario"`
	Table     string           `json:"table,omitempty"`
	Result    runner.Result    `json:"result,omitempty"`
	Reason    string           `json:"reason,omitempty"`
	Cause     string           `json:"cause,omitempty"`
	Phase     string           `json:"phase,omitempty"`
	Step      string           `json:"step,omitempty"`
	Case      string           `json:"case,omitempty"`
	Message   string           `json:"message,omitempty"`
	Assertion *FailedAssertion `json:"assertion,omitempty"`
}

type FailedAssertion struct {
	Kind    string `json:"kind"`
	Target  string `json:"target,omitempty"`
	Claim   *int   `json:"claim,omitempty"`
	Message string `json:"message"`
}

type Event struct {
	Label  string
	Index  int
	Total  int
	Done   bool
	Result *Result
}

type Outcome struct {
	Prepare   *workcopy.Script `json:"prepare,omitempty"`
	Logs      string           `json:"logs,omitempty"`
	Baseline  Result           `json:"baseline"`
	Mutants   []Result         `json:"mutants"`
	Counts    map[Verdict]int  `json:"counts"`
	Stopped   string           `json:"stopped,omitempty"`
	Leftovers []string         `json:"leftovers,omitempty"`
	ExitCode  int              `json:"exit_code"`
}

type Plan struct {
	RepoDir     string
	Files       []string
	Prepare     string
	PrepareLock string
	SharedDir   string
	Copy        workcopy.Env
	Mutants     []model.Mutant
	KeepGoing   bool
	Progress    func(Event)
	Describe    func(runner.Assertion) string
	Scenarios   func(ctx context.Context, dir string, env map[string]string, m *model.Mutant) (*runner.Outcome, error)
}

func Run(ctx context.Context, p Plan) (*Outcome, error) {
	if err := lifecycle.Supported(); err != nil {
		return nil, err
	}
	src, err := workcopy.Snapshot(p.RepoDir, workcopy.SourcePrefix, p.Files)
	if err != nil {
		return nil, err
	}
	out := &Outcome{Mutants: []Result{}, Counts: map[Verdict]int{}}
	defer func() {
		if err := workcopy.RemoveTree(src); err != nil {
			out.Leftovers = append(out.Leftovers, src)
		}
	}()
	out.Logs = lifecycle.ShownPath(p.Copy.LogDir)
	total := len(p.Mutants)
	if p.Prepare != "" {
		out.Prepare = p.Copy.Prepare(ctx, p.Prepare, p.PrepareLock, p.RepoDir, p.SharedDir)
	}
	if out.Prepare != nil && !out.Prepare.OK() {
		why := "the prepare script " + out.Prepare.Problem()
		out.Baseline = Result{ID: BaselineID, Verdict: Errored, Message: why, Failed: []string{}}
		out.Stopped = why + "; see " + out.Prepare.Log
		p.event(Event{Label: BaselineID, Total: total, Done: true, Result: &out.Baseline})
	} else {
		p.event(Event{Label: BaselineID, Total: total})
		out.Baseline = p.one(ctx, src, nil, BaselineID, out)
		p.event(Event{Label: BaselineID, Total: total, Done: true, Result: &out.Baseline})
	}
	switch {
	case out.Stopped != "":
	case out.Baseline.Verdict != Passed && ctx.Err() != nil:
		out.Stopped = "the run was interrupted during the baseline (the unchanged copy), so no mutant ran"
	case out.Baseline.Verdict != Passed:
		out.Stopped = "the baseline (the unchanged copy) didn't pass, so no mutant ran: " + describe(out.Baseline)
	case out.Baseline.infraStop != "":
		out.Stopped = out.Baseline.infraStop
	}
	for i := range p.Mutants {
		m := &p.Mutants[i]
		if out.Stopped != "" || ctx.Err() != nil {
			reason := out.Stopped
			if reason == "" {
				reason = "the run was interrupted"
			}
			out.Mutants = append(out.Mutants, Result{ID: m.ID, Title: m.Title, Verdict: NotRun, KilledBy: m.KilledBy, Harmless: m.Harmless, Edits: m.Edits, Failed: []string{}, Message: reason})
			continue
		}
		p.event(Event{Label: m.ID, Index: i + 1, Total: total})
		res := p.plant(ctx, src, m, out)
		p.event(Event{Label: m.ID, Index: i + 1, Total: total, Done: true, Result: &res})
		out.Mutants = append(out.Mutants, res)
		if res.infraStop != "" {
			out.Stopped = res.infraStop
		}
	}
	for _, r := range out.Mutants {
		out.Counts[r.Verdict]++
	}
	switch {
	case out.Baseline.refused:
		out.ExitCode = runner.ExitInvalid
	case out.Baseline.Verdict != Passed:
		out.ExitCode = 2
	case out.Counts[Survived]+out.Counts[KilledElsewhere]+out.Counts[FalseAlarm] > 0:
		out.ExitCode = 1
	case out.Stopped != "", out.Counts[Errored]+out.Counts[NotRun] > 0:
		out.ExitCode = 2
	default:
		out.ExitCode = 0
	}
	return out, nil
}

func (p Plan) event(ev Event) {
	if p.Progress != nil {
		p.Progress(ev)
	}
}

func describe(r Result) string {
	s := string(r.Verdict)
	if r.Message != "" {
		s += ": " + r.Message
	}
	if r.FirstError != nil && r.Verdict == Errored {
		s += "; first error: " + r.FirstError.Line()
	}
	return s
}

func (f Failure) Line() string {
	s := f.Scenario
	switch {
	case f.Table != "" && f.Step != "":
		s = "table " + f.Table
	case f.Table != "":
		s = "table " + f.Table + " case " + f.Scenario
	}
	if f.Step != "" {
		phase := "step"
		if f.Phase != "" && f.Phase != runner.PhaseVerification {
			phase = f.Phase
		}
		if f.Case != "" {
			s += " case " + f.Case
		}
		s += " " + phase + " " + f.Step
	}
	s += ": " + string(f.Result)
	var why []string
	if f.Reason != "" {
		why = append(why, f.Reason)
	}
	if f.Cause != "" {
		why = append(why, "cause "+f.Cause)
	}
	if len(why) > 0 {
		s += " (" + strings.Join(why, ", ") + ")"
	}
	if f.Message != "" {
		s += ": " + f.Message
	}
	return s
}

func (p Plan) plant(ctx context.Context, src string, m *model.Mutant, out *Outcome) Result {
	first := p.one(ctx, src, m, m.ID, out)
	if first.Verdict != FalseAlarm {
		return first
	}
	seen := strings.Join(first.Failed, ", ") + " failed with this harmless edit"
	again := p.one(ctx, src, m, m.ID+"+again", out)
	again.follow(first)
	if again.Verdict == Errored {
		again.Message = seen + ", and a second copy with the edit couldn't confirm it: " + again.Message
		return again
	}
	both := slices.DeleteFunc(slices.Clone(first.Failed), func(id string) bool { return !slices.Contains(again.Failed, id) })
	if len(both) == 0 {
		first.DurationMS, first.LeftRunning, first.hide = again.DurationMS, again.LeftRunning, again.hide
		first.Verdict = Errored
		first.Message = seen + ", but not in a second copy with the same edit, so nothing shows that the edit did it: make the scenario pass every time, then run this again"
		return first
	}
	unchanged := p.one(ctx, src, nil, m.ID+"+unchanged", out)
	unchanged.follow(again)
	again.DurationMS, again.LeftRunning, again.hide = unchanged.DurationMS, unchanged.LeftRunning, unchanged.hide
	if unchanged.Verdict != Passed {
		again.Verdict, again.FirstError, again.unrun, again.infraStop = Errored, unchanged.FirstError, unchanged.unrun, unchanged.infraStop
		again.Up, again.Down = unchanged.Up, unchanged.Down
		again.Message = seen + ", but the unchanged copy doesn't pass any more either, so nothing shows that the edit did it; the unchanged copy: " + string(unchanged.Verdict) + ", " + unchanged.Message
		return again
	}
	again.Failed = both
	again.Failures = slices.DeleteFunc(again.Failures, func(f Failure) bool { return !slices.Contains(both, f.Scenario) })
	again.Message = "failed in two copies with this harmless edit, while the unchanged copy passes: loosen the check if it asks for more than users need, or, if users would notice the edit, remove harmless"
	return again
}

func (r *Result) follow(earlier Result) {
	r.DurationMS += earlier.DurationMS
	r.LeftRunning = append(slices.Clone(earlier.LeftRunning), r.LeftRunning...)
	r.hide = append(slices.Clone(earlier.hide), r.hide...)
}

func (p Plan) one(ctx context.Context, src string, m *model.Mutant, name string, out *Outcome) (res Result) {
	began := time.Now()
	ctx = runlog.With(ctx, "copy", name)
	runlog.From(ctx).Info("copy started")
	defer func() { logCopy(ctx, res) }()
	label := BaselineID
	res = Result{ID: BaselineID, Failed: []string{}}
	if m != nil {
		label = m.ID
		res = Result{ID: m.ID, Title: m.Title, KilledBy: m.KilledBy, Harmless: m.Harmless, Edits: m.Edits, Failed: []string{}}
	}
	defer func() { res.DurationMS = time.Since(began).Milliseconds() }()
	var edit func(dir string) error
	if m != nil {
		edit = func(dir string) error {
			files, err := ApplyEdits(dir, m.Edits)
			res.Files = files
			return err
		}
	}
	vars := func(dir string) []string { return []string{"PROCTOR_MUTANT=" + label, "PROCTOR_MUTANT_DIR=" + dir} }
	c := p.Copy.Start(ctx, src, name, vars, edit, func(ctx context.Context, dir string, env map[string]string) {
		run, err := p.Scenarios(ctx, dir, env, m)
		judge(&res, run, err, m != nil, p.Describe)
	})
	out.Leftovers = append(out.Leftovers, c.Leftovers...)
	res.Up, res.Down, res.LeftRunning, res.hide = c.Up, c.Down, c.LeftRunning, c.Hidden
	if c.Problem != "" {
		res.Verdict, res.Message, res.infraStop = Errored, c.Problem, c.Stop
		if c.Up != nil && !c.Up.OK() {
			res.infraStop = upStop(c.Up, name, m != nil, p.KeepGoing, c.Interrupted)
		}
	}
	if c.Down != nil && !c.Down.OK() {
		msg := "the down script " + c.Down.Problem()
		if res.Message != "" {
			msg = res.Message + "; " + msg
		}
		res.Message = msg
		switch res.Verdict {
		case Errored:
		case FalseAlarm:
			res.Message += " (scenarios had failed: " + strings.Join(res.Failed, ", ") + ")"
		default:
			res.Message += " (the run had been " + string(res.Verdict) + ")"
		}
		res.Verdict = Errored
		res.infraStop = "the down script " + c.Down.Problem() + " for " + name + "; it may have left containers, processes or images behind, so no further copy was started"
	}
	return res
}

func logCopy(ctx context.Context, res Result) {
	log := runlog.From(ctx).With("verdict", res.Verdict, "duration_ms", res.DurationMS)
	switch res.Verdict {
	case Passed, Killed, Harmless:
		log.Info("copy ended", "failed", res.Failed)
	default:
		log.Warn("copy ended", "failed", res.Failed, "message", res.Message)
	}
}

func upStop(up *workcopy.Script, label string, mutant, keepGoing, interrupted bool) string {
	stop := "the up script " + up.Problem() + " for " + label
	switch {
	case !mutant || interrupted:
		return stop
	case up.TimedOut && keepGoing:
		return stop + "; --keep-going goes on only after an up that exits non-zero, never after one that times out: raise that limit, or leave the mutant out with --mutants"
	case up.TimedOut:
		return stop + "; the mutants after it didn't run: raise that limit, or leave the mutant out with --mutants"
	case keepGoing:
		return ""
	}
	return stop + "; the mutants after it didn't run: make the mutant build and start, or run again with --keep-going to go on after an up that fails"
}

func judge(res *Result, run *runner.Outcome, err error, mutant bool, describe func(runner.Assertion) string) {
	if err != nil {
		res.Verdict, res.Message, res.unrun = Errored, couldntRun+": "+err.Error(), true
		se, ok := errors.AsType[*runner.SetupError](err)
		res.refused = ok && se.ExitCode == runner.ExitInvalid
		return
	}
	res.RunResult, res.Summary = run.Result, &run.Summary
	for _, sc := range run.Scenarios {
		switch sc.Result {
		case runner.Fail:
			res.Failed = append(res.Failed, sc.ID)
			res.Failures = append(res.Failures, firstFailure(sc, describe))
		case runner.Error:
			res.Errors = append(res.Errors, sc.ID)
		}
	}
	defer func() {
		if res.Verdict == Errored {
			res.FirstError = firstError(run)
		}
	}()
	if !mutant {
		switch {
		case run.ExitCode == 0:
			res.Verdict = Passed
		case len(res.Failed) > 0:
			res.Verdict, res.Message = Failed, plural.Count(len(res.Failed), "scenario")+" failed on the unchanged copy"
		default:
			res.Verdict, res.Message = Errored, fmt.Sprintf("the run ended %s (exit %d)", run.Result, run.ExitCode)
		}
		return
	}
	if res.Harmless {
		switch {
		case len(res.Failed) > 0:
			res.Verdict = FalseAlarm
		case run.ExitCode == 0:
			res.Verdict = Harmless
		default:
			res.Verdict = Errored
			res.Message = fmt.Sprintf("no scenario failed, but the run ended %s (exit %d), so nothing shows that the scenarios accept the edit", run.Result, run.ExitCode)
		}
		return
	}
	hit, open := caught(res.KilledBy, run)
	switch {
	case len(res.Failed) > 0 && (len(res.KilledBy) == 0 || len(hit) > 0):
		res.Verdict = Killed
		for i, sc := range failed(run) {
			if k := slices.IndexFunc(hit, func(k model.Killer) bool { return k.Scenario == sc.ID }); k >= 0 {
				res.Failures[i] = failureAt(sc, hit[k], describe)
			}
		}
	case len(res.Failed) > 0 && len(open) > 0:
		res.Verdict = Errored
		res.Message = undecided(res.KilledBy, open, run)
	case len(res.Failed) > 0:
		res.Verdict = KilledElsewhere
		res.Message = "failed only scenarios outside killed_by (" + model.KillerList(res.KilledBy) + "); counted as survived"
		if namesSteps(res.KilledBy) {
			res.Message = "what killed_by names passed (" + model.KillerList(res.KilledBy) + "), and something else failed; counted as survived: tighten what it names, or correct killed_by"
		}
	case run.ExitCode == 0:
		res.Verdict = Survived
	default:
		res.Verdict = Errored
		res.Message = fmt.Sprintf("no scenario failed, and the run ended %s (exit %d), so nothing shows the mutant was caught", run.Result, run.ExitCode)
	}
}

func failed(run *runner.Outcome) []runner.ScenarioResult {
	var out []runner.ScenarioResult
	for _, sc := range run.Scenarios {
		if sc.Result == runner.Fail {
			out = append(out, sc)
		}
	}
	return out
}

func namesSteps(ks []model.Killer) bool {
	return slices.ContainsFunc(ks, func(k model.Killer) bool { return k.Step != "" })
}

type unsettled struct {
	killer model.Killer
	why    string
}

func caught(ks []model.Killer, run *runner.Outcome) (hit []model.Killer, open []unsettled) {
	for _, k := range ks {
		i := slices.IndexFunc(run.Scenarios, func(sc runner.ScenarioResult) bool { return sc.ID == k.Scenario })
		if i < 0 || run.Scenarios[i].Result != runner.Pass && run.Scenarios[i].Result != runner.Fail {
			open = append(open, unsettled{k, "ended without a result"})
			continue
		}
		sc := run.Scenarios[i]
		if sc.Result == runner.Pass {
			continue
		}
		if k.Step == "" {
			hit = append(hit, k)
			continue
		}
		switch did, why := stepCaught(sc, k); {
		case did:
			hit = append(hit, k)
		case why != "":
			open = append(open, unsettled{k, why})
		}
	}
	return hit, open
}

func stepCaught(sc runner.ScenarioResult, k model.Killer) (bool, string) {
	i := verificationStep(sc, k.Step)
	if i < 0 {
		return false, "didn't run"
	}
	st := sc.Steps[i]
	first := ""
	if sc.FirstFailure != "" && sc.FirstFailure != k.Step {
		first = ", since step " + sc.FirstFailure + " failed first"
	}
	switch {
	case st.Result == runner.NotRun:
		return false, "didn't run" + first
	case st.Result == runner.Error:
		return false, "ended ERROR"
	case st.AfterSkippedAct:
		return false, "ran, but an act before it was skipped" + first
	case k.Check == "" || st.Result == runner.Pass:
		return st.Result == runner.Fail, ""
	}
	judged := false
	for _, a := range st.Assertions {
		if a.Kind+" "+a.Target != k.Check {
			continue
		}
		if a.Result == runner.Fail {
			return true, ""
		}
		judged = judged || a.Result == runner.Pass
	}
	if !judged {
		return false, "failed before this check was judged"
	}
	return false, ""
}

func verificationStep(sc runner.ScenarioResult, id string) int {
	return slices.IndexFunc(sc.Steps, func(st runner.StepResult) bool { return st.Phase == runner.PhaseVerification && st.ID == id })
}

func undecided(ks []model.Killer, open []unsettled, run *runner.Outcome) string {
	if !namesSteps(ks) {
		ids := make([]string, len(open))
		for i, u := range open {
			ids[i] = u.killer.Scenario
		}
		return fmt.Sprintf("only scenarios outside killed_by failed, and of killed_by %s ended without a result, so nothing shows whether they catch the mutant; the run ended %s (exit %d)", strings.Join(ids, ", "), run.Result, run.ExitCode)
	}
	parts := make([]string, len(open))
	for i, u := range open {
		parts[i] = u.killer.String() + " " + u.why
	}
	return "something failed, but nothing shows whether what killed_by names catches the mutant: " + strings.Join(parts, "; ") + ". Plant a smaller defect, or name in killed_by what fails first"
}

func firstFailure(sc runner.ScenarioResult, describe func(runner.Assertion) string) Failure {
	return failureAt(sc, model.Killer{Step: sc.FirstFailure}, describe)
}

func failureAt(sc runner.ScenarioResult, k model.Killer, describe func(runner.Assertion) string) Failure {
	f := Failure{Scenario: sc.ID, Table: sc.Table, Reason: sc.Reason, Message: sc.Message}
	i := verificationStep(sc, cmp.Or(k.Step, sc.FirstFailure))
	if i < 0 || sc.Steps[i].Result != runner.Fail {
		return f
	}
	st := sc.Steps[i]
	f.Step, f.Case, f.Reason, f.Message = st.ID, st.Case, cmp.Or(st.Reason, f.Reason), cmp.Or(st.Message, f.Message)
	for _, a := range st.Assertions {
		if a.Result == runner.Fail && (k.Check == "" || a.Kind+" "+a.Target == k.Check) {
			f.Assertion = &FailedAssertion{Kind: a.Kind, Target: a.Target, Claim: a.Claim, Message: describe(a)}
			break
		}
	}
	return f
}

func firstError(run *runner.Outcome) *Failure {
	for _, want := range []runner.Result{runner.Error, runner.NotRun} {
		for _, sc := range run.Scenarios {
			if sc.Result != want {
				continue
			}
			f := Failure{Scenario: sc.ID, Table: sc.Table, Result: sc.Result, Reason: sc.Reason, Cause: sc.Cause, Message: sc.Message}
			for _, st := range sc.Steps {
				if st.Result != runner.Error {
					continue
				}
				f.Phase, f.Step, f.Case, f.Result = st.Phase, st.ID, st.Case, st.Result
				f.Reason, f.Cause, f.Message = st.Reason, st.Cause, st.Message
				break
			}
			return &f
		}
	}
	return nil
}

func ApplyEdits(dir string, edits []model.Edit) ([]FileHash, error) {
	var order []string
	byFile := map[string][]int{}
	for i, e := range edits {
		if _, ok := byFile[e.File]; !ok {
			order = append(order, e.File)
		}
		byFile[e.File] = append(byFile[e.File], i)
	}
	var hashes []FileHash
	for _, f := range order {
		full := filepath.Join(dir, filepath.FromSlash(f))
		fi, err := os.Lstat(full)
		if err != nil || !fi.Mode().IsRegular() {
			return hashes, fmt.Errorf("the edit didn't apply: %s isn't a regular file in the copy", f)
		}
		data, err := os.ReadFile(full)
		if err != nil {
			return hashes, err
		}
		var es []model.Edit
		for _, i := range byFile[f] {
			es = append(es, edits[i])
		}
		changed, err := model.ApplyEdits(string(data), es, byFile[f])
		if err != nil {
			return hashes, fmt.Errorf("%s: %v", f, err)
		}
		if err := os.WriteFile(full, []byte(changed), fi.Mode().Perm()); err != nil {
			return hashes, err
		}
		hashes = append(hashes, FileHash{File: f, Before: sum(data), After: sum([]byte(changed))})
	}
	return hashes, nil
}

func sum(b []byte) string {
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}
