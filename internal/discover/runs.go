package discover

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/bezmoradi/proctor/protocol/plural"
	"proctor/internal/integrity"
	"proctor/internal/model"
	"proctor/internal/runner"
)

type scenarioRef struct {
	path string
	spec *model.Spec
	sc   *model.Scenario
}

const (
	runHeld      = "held"
	runCaught    = "caught"
	runFailed    = "failed"
	runDiscarded = "discarded"
	runNotRun    = "not_run"
)

type stateRun struct {
	status  string
	reason  string
	fails   []Failure
	skipped []string
	refused bool
	onLog   bool

	unjudged []string
	implied  []runner.Implied
	moves    []traced
}

func (r stateRun) failedText() string {
	return r.fails[0].Where() + " failed: " + r.messageAndRest()
}

func (r stateRun) messageAndRest() string {
	return r.fails[0].Message + othersText(r.fails[1:]) + skippedCleanupClause("; its ", r.skipped)
}

func (r stateRun) leftText() string {
	ids := []string{}
	logs := []string{""}
	for _, f := range r.fails {
		switch {
		case f.OnLog():
			logs = append(logs, f.Message)
		case !slices.Contains(ids, f.Invariant):
			ids = append(ids, f.Invariant)
		}
	}
	return environmentInvariants(ids) + strings.Join(logs, "; ") + skippedCleanupClause("; its ", r.skipped)
}

func environmentInvariants(ids []string) string {
	return "environment " + plural.Word(len(ids), "invariant ", "invariants ") + strings.Join(ids, ", ")
}

func (e *engine) run(ctx context.Context, rep *integrity.Report, specs []runner.SpecFile, derived bool, rows map[string]*row) (*runner.Outcome, error) {
	out, err := e.runOn(ctx, side{dir: e.dir, env: e.env, run: e.p.Run}, rep, specs, derived)
	if err == nil && e.imp != nil {
		e.imp.collect(out, rows, e)
	}
	return out, err
}

type violationError struct {
	msgs []string
}

func (v *violationError) Error() string {
	return strings.Join(v.msgs, "; ")
}

func (e *engine) runOn(ctx context.Context, s side, rep *integrity.Report, specs []runner.SpecFile, derived bool) (*runner.Outcome, error) {
	out, err := s.run(ctx, s.dir, s.env, rep, specs, derived)
	if se, ok := errors.AsType[*runner.SetupError](err); ok && se.ExitCode == runner.ExitIntegrity {
		return nil, e.violated(se.Msgs)
	}
	if _, refused := refusedByDrivers(err); err != nil && !refused && ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if err != nil {
		return nil, err
	}
	if len(out.Violations) > 0 {
		return nil, e.violated(out.Violations)
	}
	e.noteLogSecrets(out)
	e.settle(out)
	return out, nil
}

func (e *engine) noteLogSecrets(out *runner.Outcome) {
	if l := out.LogSecrets; l != nil && l.Result != runner.Pass && !slices.Contains(e.out.Inconclusive, l.Message) {
		e.out.Inconclusive = append(e.out.Inconclusive, l.Message)
	}
}

func (e *engine) violated(msgs []string) error {
	err := &violationError{msgs: msgs}
	if !e.out.violated {
		e.out.violated = true
		e.stop = "an integrity violation stopped the run, as it stops proctor run: " + err.Error()
	}
	return err
}

func (e *engine) cantRun(what string, err error) string {
	if e.stop == "" && !errors.Is(err, context.DeadlineExceeded) && !errors.Is(err, context.Canceled) {
		e.stop = what + ": " + err.Error()
	}
	return e.notRunReason()
}

func (e *engine) settle(out *runner.Outcome) {
	if e.dirty != "" {
		return
	}
	if len(out.DirtyStart) > 0 {
		e.dirty = "the environment invariant " + out.DirtyStart[0].ID + " already failed before a run, so what a run leaves behind can't be told apart from what an earlier run left"
		return
	}
	for _, sc := range out.Scenarios {
		for _, list := range [][]runner.StepResult{sc.LeftStateBehind, sc.InvariantErrors} {
			var failed []string
			for _, inv := range list {
				if inv.Result == runner.Fail {
					failed = append(failed, inv.ID)
				}
			}
			if len(failed) > 0 {
				e.dirty = "the " + environmentInvariants(failed) + " failed after " + sc.ID + skippedCleanupClause(", whose ", skippedCleanup(sc)) + ", so what a later run leaves behind can't be told apart from it"
				return
			}
		}
		if sc.DirtySince != "" {
			e.dirty = "the environment was left in a state its invariants find wrong since " + sc.DirtySince + ", so what a later run leaves behind can't be told apart from it"
			return
		}
	}
}

func (e *engine) haltReason(ctx context.Context) string {
	if e.stop != "" || e.dirty != "" || ctx.Err() != nil || e.wall.Err() != nil {
		return e.notRunReason()
	}
	return ""
}

func (e *engine) notRunReason() string {
	switch {
	case e.stop != "":
		return e.stop
	case e.dirty != "":
		return e.dirty
	case errors.Is(e.wall.Err(), context.DeadlineExceeded):
		return "budget.wall ran out"
	}
	return "the run was interrupted"
}

func (e *engine) runScenario(ctx context.Context, ref scenarioRef, sc model.Scenario, derived bool) stateRun {
	return e.runScenarios(ctx, ref, []model.Scenario{sc}, derived)[0]
}

func (e *engine) runScenarios(ctx context.Context, ref scenarioRef, scs []model.Scenario, derived bool) []stateRun {
	res := make([]stateRun, len(scs))
	fill := func(r stateRun) []stateRun {
		for i := range res {
			res[i] = r
		}
		return res
	}
	if why := e.haltReason(ctx); why != "" {
		return fill(stateRun{status: runNotRun, reason: why})
	}
	cp := *ref.spec
	cp.Scenarios = scs
	out, err := e.run(e.wall, e.base, []runner.SpecFile{{Path: ref.path, Spec: &cp}}, derived, nil)
	if err != nil {
		if reason, ok := refusedByDrivers(err); ok {
			if len(scs) == 1 {
				return fill(stateRun{status: runDiscarded, refused: true, reason: reason})
			}
			h := len(scs) / 2
			return append(e.runScenarios(ctx, ref, scs[:h], derived), e.runScenarios(ctx, ref, scs[h:], derived)...)
		}
		return fill(stateRun{status: runNotRun, reason: e.cantRun("the scenarios couldn't run", err)})
	}
	for i, sc := range scs {
		res[i] = e.judgeState(out, sc.ID)
		res[i].implied = impliedBy(out, sc.ID)
	}
	return res
}

func impliedBy(out *runner.Outcome, id string) []runner.Implied {
	var implied []runner.Implied
	for _, sc := range out.Scenarios {
		if sc.ID != id {
			continue
		}
		for _, st := range sc.Steps {
			implied = append(implied, st.Implied...)
		}
	}
	return implied
}

func (e *engine) judgeState(out *runner.Outcome, id string) stateRun {
	i := slices.IndexFunc(out.Scenarios, func(s runner.ScenarioResult) bool { return s.ID == id })
	if len(out.DirtyStart) > 0 || i >= 0 && out.Scenarios[i].DirtySince != "" {
		return stateRun{status: runNotRun, reason: e.dirty}
	}
	if i < 0 {
		return stateRun{status: runDiscarded, reason: "the run reported no result for it"}
	}
	sc := out.Scenarios[i]
	w := e.windowOf(out, sc)
	if len(sc.InvariantErrors) > 0 {
		return stateRun{status: runDiscarded, reason: invariantErrored(sc.InvariantErrors[0])}
	}
	if sc.Reason == runner.ReasonAborted && e.wall.Err() != nil {
		return stateRun{status: runNotRun, reason: e.notRunReason()}
	}
	if sc.Result == runner.NotRun {
		msg := sc.Message
		for _, st := range sc.Steps {
			if msg == "" {
				msg = st.Message
			}
		}
		return stateRun{status: runDiscarded, reason: strings.TrimSpace(string(sc.Result) + " " + sc.Reason + ": " + msg)}
	}
	if sc.Cleanup == runner.Fail || sc.Cleanup == runner.Error {
		return stateRun{status: runDiscarded, reason: e.cleanupReason(sc)}
	}
	fails, skipped := e.failures(sc, w), skippedCleanup(sc)
	if len(fails) > 0 && fails[0].Invariant == "" {
		return stateRun{status: runFailed, fails: fails, skipped: skipped, unjudged: unjudgedSteps(sc)}
	}
	for _, st := range sc.Steps {
		if (st.Phase == runner.PhaseVerification || st.Phase == runner.PhaseSetup) && st.Result != runner.Pass {
			return stateRun{status: runDiscarded, reason: strings.TrimSpace(fmt.Sprintf("%s step %s didn't pass: %s %s", st.Phase, st.ID, strings.TrimSpace(string(st.Result)+" "+st.Reason), e.stepMessage(st))) + w.clause()}
		}
	}
	if len(fails) > 0 {
		return stateRun{status: runCaught, fails: fails, skipped: skipped}
	}
	if sc.Result == runner.Pass {
		return stateRun{status: runHeld}
	}
	if w.onlyReason(sc) {
		return stateRun{status: runDiscarded, onLog: true, reason: w.failedText()}
	}
	where, why := unfinishedCleanup(sc)
	if sc.Message != "" {
		why = sc.Message
	}
	if why == "" {
		why = w.unreadText(sc)
	}
	return stateRun{status: runDiscarded, onLog: sc.Reason == runner.ReasonAppLogs, reason: strings.TrimSpace(string(sc.Result) + " " + sc.Reason + where + ": " + why)}
}

func (e *engine) stepMessage(st runner.StepResult) string {
	if st.Message != "" {
		return st.Message
	}
	for _, a := range st.Assertions {
		if a.Result == runner.Fail {
			return strings.TrimSpace(a.Kind + " " + a.Target + ": " + e.p.Describe(a))
		}
	}
	return ""
}

func (e *engine) cleanupReason(sc runner.ScenarioResult) string {
	reason := "its cleanup step " + sc.CleanupFailure + " didn't pass"
	for _, st := range sc.Steps {
		if (st.Phase == runner.PhaseCleanup || st.Phase == runner.PhaseTeardown) && st.ID == sc.CleanupFailure {
			if msg := e.stepMessage(st); msg != "" {
				return reason + ": " + msg
			}
		}
	}
	return reason
}

func (e *engine) assertion(step string, a runner.Assertion) Assertion {
	return assertionOf(step, a, e.p.Describe)
}

func assertionOf(step string, a runner.Assertion, describe func(runner.Assertion) string) Assertion {
	return Assertion{Step: step, Kind: a.Kind, Target: a.Target, Claim: a.Claim, Message: describe(a)}
}

func refusedByDrivers(err error) (string, bool) {
	se, ok := errors.AsType[*runner.SetupError](err)
	if !ok || se.ExitCode != runner.ExitInvalid {
		return "", false
	}
	return "refused by the drivers' checks: " + strings.Join(se.Msgs, "; "), true
}

func invariantErrored(st runner.StepResult) string {
	return strings.TrimSpace("an environment invariant errored after it: " + st.ID + " " + st.Reason + " " + st.Message)
}

func writeInCopy(dir, root, p string, content []byte) error {
	if !strings.HasPrefix(p, "environments/") || path.Clean(p) != p || strings.Contains(p, `\`) {
		return fmt.Errorf("file %q isn't a clean path under environments/ in %s", p, root)
	}
	full := filepath.Join(dir, filepath.FromSlash(root+"/"+p))
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		return err
	}
	return os.WriteFile(full, content, 0o644)
}

func removeInCopy(dir, root, p string) error {
	err := os.Remove(filepath.Join(dir, filepath.FromSlash(root+"/"+p)))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

func (e *engine) removeFiles(rows []*row, dirs ...string) {
	for _, rw := range rows {
		for _, fl := range rw.files {
			for _, dir := range dirs {
				if err := removeInCopy(dir, e.root, fl.Path); err != nil && e.stop == "" {
					e.stop = fmt.Sprintf("removing case %s's file %s from the copy: %v", rw.id, fl.Path, err)
				}
			}
		}
	}
}

func share(total, n, i int) int {
	s := total / n
	if i < total%n {
		s++
	}
	return s
}

func (c *Counts) add(d Counts) {
	c.Requested += d.Requested
	c.Generated += d.Generated
	c.Duplicate += d.Duplicate
	c.Discarded += d.Discarded
	c.Unjudged += d.Unjudged
	c.Executed += d.Executed
	c.Passed += d.Passed
	c.Failed += d.Failed
	c.NotRun += d.NotRun
}

func runSpecs(specs []integrity.SpecFile) []runner.SpecFile {
	out := make([]runner.SpecFile, len(specs))
	for i, sf := range specs {
		out[i] = runner.SpecFile{Path: sf.Path, Spec: sf.Spec}
	}
	return out
}

func specAt(specs []integrity.SpecFile, p string) []runner.SpecFile {
	for _, sf := range specs {
		if sf.Path == p {
			return []runner.SpecFile{{Path: sf.Path, Spec: sf.Spec}}
		}
	}
	return nil
}
