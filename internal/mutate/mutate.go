package mutate

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"proctor/internal/lifecycle"
	"proctor/internal/model"
	"proctor/internal/runner"
)

type Verdict string

const (
	Killed          Verdict = "killed"
	Survived        Verdict = "survived"
	KilledElsewhere Verdict = "killed_elsewhere"
	Errored         Verdict = "error"
	NotRun          Verdict = "not_run"
	Passed          Verdict = "passed"
	Failed          Verdict = "failed"
)

const BaselineID = model.BaselineID

type Script struct {
	lifecycle.Script
	LogTail []string `json:"log_tail,omitempty"`
}

type FileHash struct {
	File   string `json:"file"`
	Before string `json:"sha256_before"`
	After  string `json:"sha256_after"`
}

type Result struct {
	ID          string          `json:"id"`
	Title       string          `json:"title,omitempty"`
	Verdict     Verdict         `json:"verdict"`
	Message     string          `json:"message,omitempty"`
	KilledBy    []string        `json:"killed_by,omitempty"`
	Edits       []model.Edit    `json:"edits,omitempty"`
	Failed      []string        `json:"failed_scenarios"`
	Failures    []Failure       `json:"failures,omitempty"`
	Errors      []string        `json:"error_scenarios,omitempty"`
	FirstError  *Failure        `json:"first_error,omitempty"`
	Files       []FileHash      `json:"files,omitempty"`
	Up          *Script         `json:"up,omitempty"`
	Down        *Script         `json:"down,omitempty"`
	LeftRunning []string        `json:"left_running,omitempty"`
	RunResult   string          `json:"run_result,omitempty"`
	Summary     *runner.Summary `json:"summary,omitempty"`
	DurationMS  int64           `json:"duration_ms"`

	infraStop string
	hide      []string
}

func (r Result) Hidden() []string { return r.hide }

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
	Prepare   *Script         `json:"prepare,omitempty"`
	Logs      string          `json:"logs,omitempty"`
	Baseline  Result          `json:"baseline"`
	Mutants   []Result        `json:"mutants"`
	Counts    map[Verdict]int `json:"counts"`
	Stopped   string          `json:"stopped,omitempty"`
	Leftovers []string        `json:"leftovers,omitempty"`
	ExitCode  int             `json:"exit_code"`
}

type Plan struct {
	RepoDir     string
	Files       []string
	Prepare     string
	Up, Down    string
	PrepareLock string
	LogDir      string
	Marker      string
	Mutants     []model.Mutant
	UpTimeout   time.Duration
	DownTimeout time.Duration
	KeepGoing   bool
	Env         []string
	SharedDir   string
	InstanceDir string
	Progress    func(Event)
	Describe    func(runner.Assertion) string
	Scenarios   func(ctx context.Context, dir string, env map[string]string, m *model.Mutant) (*runner.Outcome, error)
}

func Run(ctx context.Context, p Plan) (*Outcome, error) {
	if err := lifecycle.Supported(); err != nil {
		return nil, err
	}
	src, err := snapshot(p.RepoDir, p.Files)
	if err != nil {
		return nil, err
	}
	out := &Outcome{Mutants: []Result{}, Counts: map[Verdict]int{}}
	defer func() {
		if err := removeTree(src); err != nil {
			out.Leftovers = append(out.Leftovers, src)
		}
	}()
	out.Logs = p.LogDir
	total := len(p.Mutants)
	if p.Prepare != "" {
		out.Prepare = p.prepare(ctx)
	}
	if out.Prepare != nil && !out.Prepare.OK() {
		why := "the prepare script " + out.Prepare.Problem()
		out.Baseline = Result{ID: BaselineID, Verdict: Errored, Message: why, Failed: []string{}}
		out.Stopped = why + "; see " + out.Prepare.Log
		p.event(Event{Label: BaselineID, Total: total, Done: true, Result: &out.Baseline})
	} else {
		p.event(Event{Label: BaselineID, Total: total})
		out.Baseline = p.one(ctx, src, nil, out)
		p.event(Event{Label: BaselineID, Total: total, Done: true, Result: &out.Baseline})
	}
	switch {
	case out.Stopped != "":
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
			out.Mutants = append(out.Mutants, Result{ID: m.ID, Title: m.Title, Verdict: NotRun, KilledBy: m.KilledBy, Edits: m.Edits, Failed: []string{}, Message: reason})
			continue
		}
		p.event(Event{Label: m.ID, Index: i + 1, Total: total})
		res := p.one(ctx, src, m, out)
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
	case out.Baseline.Verdict != Passed:
		out.ExitCode = 2
	case out.Counts[Survived]+out.Counts[KilledElsewhere] > 0:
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

func (p Plan) prepare(ctx context.Context) *Script {
	logPath := filepath.Join(p.LogDir, "prepare.log")
	release, err := lifecycle.Lock(ctx, p.PrepareLock)
	if err != nil {
		return &Script{Script: lifecycle.Script{Path: p.Prepare, ExitCode: -1, Error: "couldn't take its lock: " + err.Error(), Log: logPath}}
	}
	defer release()
	s := p.script(ctx, nil, p.Prepare, p.RepoDir, nil, lifecycle.ScriptEnv("PROCTOR_INSTANCES=1", lifecycle.SharedDirVar+"="+p.SharedDir, lifecycle.CheckoutVar+"="+p.RepoDir), p.UpTimeout, logPath)
	return &s
}

func (p Plan) script(ctx context.Context, g *lifecycle.Group, path, workDir string, args, env []string, timeout time.Duration, logPath string) Script {
	f, err := os.OpenFile(logPath, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return Script{Script: lifecycle.Script{Path: path, ExitCode: -1, Error: "cannot open its log: " + err.Error(), Log: logPath}}
	}
	defer f.Close()
	s := g.Run(ctx, path, workDir, args, env, timeout, f)
	s.Log = logPath
	return Script{Script: s}
}

func describe(r Result) string {
	s := string(r.Verdict)
	if r.Message != "" {
		s += ": " + r.Message
	}
	return s
}

func (p Plan) one(ctx context.Context, src string, m *model.Mutant, out *Outcome) (res Result) {
	began := time.Now()
	label := BaselineID
	res = Result{ID: BaselineID, Failed: []string{}}
	if m != nil {
		label = m.ID
		res = Result{ID: m.ID, Title: m.Title, KilledBy: m.KilledBy, Edits: m.Edits, Failed: []string{}}
	}
	defer func() { res.DurationMS = time.Since(began).Milliseconds() }()
	dir, err := os.MkdirTemp("", "proctor-mutant-*")
	if err != nil {
		res.Verdict, res.Message = Errored, "cannot create the copy: "+err.Error()
		res.infraStop = "the copy for " + label + " couldn't be created: " + err.Error()
		return res
	}
	defer func() {
		if err := removeTree(dir); err != nil {
			out.Leftovers = append(out.Leftovers, dir)
		}
	}()
	if err := clone(src, dir); err != nil {
		res.Verdict, res.Message = Errored, "cannot copy the working tree: "+err.Error()
		res.infraStop = "the copy for " + label + " couldn't be made: " + err.Error()
		return res
	}
	if m != nil {
		files, err := applyEdits(dir, m.Edits)
		res.Files = files
		if err != nil {
			res.Verdict, res.Message = Errored, err.Error()
			return res
		}
	}
	envDir, err := os.MkdirTemp("", "proctor-mutant-env-*")
	if err != nil {
		res.Verdict, res.Message = Errored, "cannot create the folder for PROCTOR_ENV_FILE: "+err.Error()
		res.infraStop = "the PROCTOR_ENV_FILE folder for " + label + " couldn't be created: " + err.Error()
		return res
	}
	defer func() {
		if err := os.RemoveAll(envDir); err != nil {
			out.Leftovers = append(out.Leftovers, envDir)
		}
	}()
	envFile := filepath.Join(envDir, "env")
	if err := os.WriteFile(envFile, nil, 0o600); err != nil {
		res.Verdict, res.Message = Errored, "cannot create PROCTOR_ENV_FILE: "+err.Error()
		res.infraStop = "PROCTOR_ENV_FILE for " + label + " couldn't be created: " + err.Error()
		return res
	}
	if p.InstanceDir != "" {
		if err := emptyFolder(p.InstanceDir); err != nil {
			res.Verdict, res.Message = Errored, "cannot empty PROCTOR_INSTANCE_DIR: "+err.Error()
			res.infraStop = "PROCTOR_INSTANCE_DIR for " + label + " couldn't be emptied: " + err.Error()
			return res
		}
	}
	group, err := lifecycle.HoldGroup()
	if err != nil {
		res.Verdict, res.Message = Errored, err.Error()
		res.infraStop = err.Error()
		return res
	}
	env := scriptEnv(label, dir, envFile, p.Env)
	up, down, workDir := filepath.Join(dir, filepath.FromSlash(p.Up)), filepath.Join(dir, filepath.FromSlash(p.Down)), dir
	if p.Marker != "" {
		if err := os.WriteFile(p.Marker, nil, 0o600); err != nil {
			_, _ = group.Stop()
			res.Verdict, res.Message = Errored, "cannot mark the instance as started: "+err.Error()
			res.infraStop = res.Message
			return res
		}
	}
	res.Up = ptr(p.script(ctx, group, up, workDir, nil, env, p.UpTimeout, filepath.Join(p.LogDir, label+".up.log")))
	if res.Up.OK() {
		vars, err := lifecycle.ReadEnvFile(envFile)
		if err != nil {
			res.Verdict, res.Message = Errored, "PROCTOR_ENV_FILE, as the up script left it: "+err.Error()
		} else {
			run, err := p.Scenarios(ctx, dir, vars, m)
			judge(&res, run, err, m != nil, p.Describe)
		}
	} else {
		res.Verdict, res.Message = Errored, "the up script "+res.Up.Problem()
		res.infraStop = upStop(res.Up, label, m != nil, p.KeepGoing, ctx.Err() != nil)
	}
	res.Down = ptr(p.script(context.WithoutCancel(ctx), group, down, workDir, nil, env, p.DownTimeout, filepath.Join(p.LogDir, label+".down.log")))
	left, gerr := group.Stop()
	res.LeftRunning = left
	if gerr != nil {
		res.LeftRunning = append(res.LeftRunning, gerr.Error())
	}
	if !res.Down.OK() {
		msg := "the down script " + res.Down.Problem()
		if res.Message != "" {
			msg = res.Message + "; " + msg
		}
		res.Message = msg
		if res.Verdict != Errored {
			res.Message += " (the run had been " + string(res.Verdict) + ")"
		}
		res.Verdict = Errored
		res.infraStop = "the down script " + res.Down.Problem() + " for " + label + "; it may have left containers, processes or images behind, so no further copy was started"
	} else if p.Marker != "" {
		_ = os.Remove(p.Marker)
	}
	if !res.Up.OK() || !res.Down.OK() {
		res.hide = lifecycle.EnvFileSecrets(envFile)
	}
	return res
}

func upStop(up *Script, label string, mutant, keepGoing, interrupted bool) string {
	stop := "the up script " + up.Problem() + " for " + label
	switch {
	case !mutant || interrupted:
		return stop
	case up.TimedOut && keepGoing:
		return stop + "; --keep-going goes on only after an up that exits non-zero, never after one that times out: give up more time with --up-timeout, or leave the mutant out with --mutants"
	case up.TimedOut:
		return stop + "; the mutants after it didn't run: give up more time with --up-timeout, or leave the mutant out with --mutants"
	case keepGoing:
		return ""
	}
	return stop + "; the mutants after it didn't run: make the mutant build and start, or run again with --keep-going to go on after an up that fails"
}

func judge(res *Result, run *runner.Outcome, err error, mutant bool, describe func(runner.Assertion) string) {
	if err != nil {
		res.Verdict, res.Message = Errored, "the scenarios couldn't run: "+err.Error()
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
			res.Verdict, res.Message = Failed, fmt.Sprintf("%d scenario(s) failed on the unchanged copy", len(res.Failed))
		default:
			res.Verdict, res.Message = Errored, fmt.Sprintf("the run ended %s (exit %d)", run.Result, run.ExitCode)
		}
		return
	}
	switch {
	case len(res.Failed) > 0 && len(res.KilledBy) > 0 && !anyIn(res.KilledBy, res.Failed):
		res.Verdict = KilledElsewhere
		res.Message = "failed only scenarios outside killed_by (" + strings.Join(res.KilledBy, ", ") + "); counted as survived"
	case len(res.Failed) > 0:
		res.Verdict = Killed
	case run.ExitCode == 0:
		res.Verdict = Survived
	default:
		res.Verdict = Errored
		res.Message = fmt.Sprintf("no scenario failed, and the run ended %s (exit %d), so nothing shows the mutant was caught", run.Result, run.ExitCode)
	}
}

func firstFailure(sc runner.ScenarioResult, describe func(runner.Assertion) string) Failure {
	f := Failure{Scenario: sc.ID, Table: sc.Table, Reason: sc.Reason, Message: sc.Message}
	for _, st := range sc.Steps {
		if st.Phase != runner.PhaseVerification || st.Result != runner.Fail || st.ID != sc.FirstFailure {
			continue
		}
		f.Step, f.Case = st.ID, st.Case
		if st.Reason != "" {
			f.Reason = st.Reason
		}
		if st.Message != "" {
			f.Message = st.Message
		}
		for _, a := range st.Assertions {
			if a.Result != runner.Fail {
				continue
			}
			text := a.Message
			if describe != nil {
				text = describe(a)
			}
			f.Assertion = &FailedAssertion{Kind: a.Kind, Target: a.Target, Claim: a.Claim, Message: text}
			break
		}
		break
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
			if f.Message == "" && sc.Reason == runner.ReasonEnvironmentNotReady {
				f.Message = run.Readiness
			}
			return &f
		}
	}
	return nil
}

func anyIn(want, got []string) bool {
	for _, w := range want {
		for _, g := range got {
			if w == g {
				return true
			}
		}
	}
	return false
}

func applyEdits(dir string, edits []model.Edit) ([]FileHash, error) {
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

func scriptEnv(label, dir, envFile string, extra []string) []string {
	return lifecycle.ScriptEnv(append([]string{"PROCTOR_MUTANT=" + label, "PROCTOR_MUTANT_DIR=" + dir, lifecycle.EnvFileVar + "=" + envFile, lifecycle.CheckoutVar + "=" + dir}, extra...)...)
}

func emptyFolder(dir string) error {
	if err := os.RemoveAll(dir); err != nil {
		return err
	}
	return os.Mkdir(dir, 0o700)
}

func ptr[T any](v T) *T { return &v }
