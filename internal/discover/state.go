package discover

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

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
	catches []CheckpointCatch
	step    string
	sig     Assertion
}

func (e *engine) run(ctx context.Context, rep *integrity.Report, specs []runner.SpecFile, derived bool, rows map[string]*row) (*runner.Outcome, error) {
	out, err := e.p.Run(ctx, e.dir, e.env, rep, specs, derived)
	if err == nil && e.imp != nil {
		e.imp.collect(out, rows, e.p.Describe)
	}
	return out, err
}

func (e *engine) runScenario(ctx context.Context, ref scenarioRef, sc model.Scenario, derived bool) stateRun {
	if e.stop != "" || ctx.Err() != nil || e.wall.Err() != nil {
		return stateRun{status: runNotRun, reason: e.notRunReason()}
	}
	cp := *ref.spec
	cp.Scenarios = []model.Scenario{sc}
	out, err := e.run(e.wall, e.base, []runner.SpecFile{{Path: ref.path, Spec: &cp}}, derived, nil)
	if err != nil {
		if se, ok := errors.AsType[*runner.SetupError](err); ok && (se.ExitCode == runner.ExitInvalid || se.ExitCode == runner.ExitIntegrity) {
			return stateRun{status: runDiscarded, reason: "refused by the drivers' checks: " + strings.Join(se.Msgs, "; ")}
		}
		e.stop = "the scenarios couldn't run: " + err.Error()
		return stateRun{status: runNotRun, reason: e.stop}
	}
	return e.judgeState(out, sc.ID)
}

func (e *engine) judgeState(out *runner.Outcome, id string) stateRun {
	if len(out.DirtyStart) > 0 {
		e.dirty = "the environment invariant " + out.DirtyStart[0].ID + " already failed before it ran, so what a run leaves behind can't be told apart from what an earlier run left"
		return stateRun{status: runDiscarded, reason: e.dirty}
	}
	i := slices.IndexFunc(out.Scenarios, func(s runner.ScenarioResult) bool { return s.ID == id })
	if i < 0 {
		return stateRun{status: runDiscarded, reason: "the run reported no result for it"}
	}
	sc := out.Scenarios[i]
	if len(sc.InvariantErrors) > 0 {
		st := sc.InvariantErrors[0]
		return stateRun{status: runDiscarded, reason: strings.TrimSpace("an environment invariant errored after it: " + st.ID + " " + st.Reason + " " + st.Message)}
	}
	if sc.Reason == runner.ReasonAborted && e.wall.Err() != nil {
		return stateRun{status: runNotRun, reason: e.notRunReason()}
	}
	if sc.Cleanup == runner.Fail || sc.Cleanup == runner.Error {
		return stateRun{status: runDiscarded, reason: "its cleanup step " + sc.CleanupFailure + " didn't pass"}
	}
	for _, st := range sc.Steps {
		if st.Phase != runner.PhaseVerification && st.Phase != runner.PhaseSetup {
			continue
		}
		if st.Result == runner.Fail && st.Phase == runner.PhaseVerification {
			for _, a := range st.Assertions {
				if a.Result == runner.Fail {
					return stateRun{status: runFailed, step: st.ID, sig: e.assertion(st.ID, a)}
				}
			}
		}
		if st.Result != runner.Pass {
			return stateRun{status: runDiscarded, reason: strings.TrimSpace(fmt.Sprintf("%s step %s didn't pass: %s %s %s", st.Phase, st.ID, st.Result, st.Reason, st.Message))}
		}
	}
	var catches []CheckpointCatch
	for _, inv := range sc.LeftStateBehind {
		if inv.Result != runner.Fail {
			continue
		}
		for _, a := range inv.Assertions {
			if a.Result == runner.Fail {
				catches = append(catches, CheckpointCatch{Invariant: inv.ID, Assertion: e.assertion(inv.ID, a)})
				break
			}
		}
	}
	if len(catches) > 0 {
		e.dirty = "the environment invariant " + catches[0].Invariant + " failed after an earlier run, so what a later run leaves behind can't be told apart from it"
		return stateRun{status: runCaught, catches: catches}
	}
	if sc.Result == runner.Pass {
		return stateRun{status: runHeld}
	}
	return stateRun{status: runDiscarded, reason: strings.TrimSpace(string(sc.Result) + " " + sc.Reason + ": " + sc.Message)}
}

func (e *engine) assertion(step string, a runner.Assertion) Assertion {
	return Assertion{Step: step, Kind: a.Kind, Target: a.Target, Message: e.describe(a)}
}

func prefix(sc *model.Scenario, k int) model.Scenario {
	p := *sc
	p.Steps = slices.Clone(sc.Steps[:k])
	return p
}

func (e *engine) checkpoints(ctx context.Context) {
	for _, id := range e.p.Campaign.Checkpoints {
		ref, ok := e.scenarios[id]
		cp := Checkpoint{Scenario: id, Checked: []int{}}
		switch {
		case !ok:
			cp.Status, cp.Reason = CheckpointNotRun, "no listed specification has a scenario "+id
		case len(e.base.Config.Invariants) == 0:
			cp.Specification, cp.Steps = ref.path, len(ref.sc.Steps)
			cp.Status, cp.Reason = CheckpointNotRun, "proctor.yaml declares no environment invariants, so there is nothing to check after each step"
		default:
			cp.Specification, cp.Steps = ref.path, len(ref.sc.Steps)
			e.checkpoint(ctx, ref, &cp)
		}
		slices.Sort(cp.Checked)
		e.note("checkpoints %s: %s, %d of %d steps checked", id, cp.Status, len(cp.Checked), cp.Steps)
		e.out.Checkpoints = append(e.out.Checkpoints, cp)
	}
}

func (e *engine) checkpoint(ctx context.Context, ref scenarioRef, cp *Checkpoint) {
	n := cp.Steps
	full := e.runScenario(ctx, ref, *ref.sc, false)
	switch full.status {
	case runHeld:
		cp.Checked = append(cp.Checked, n)
	case runNotRun:
		cp.Status, cp.Reason = CheckpointNotRun, full.reason
		return
	case runCaught:
		cp.Status, cp.Reason = CheckpointInconclusive, "its full run leaves state behind (environment invariant "+full.catches[0].Invariant+"), which proctor run reports; a checkpoint looks for state that is wrong only partway through"
		return
	case runFailed:
		cp.Status, cp.Reason = CheckpointInconclusive, "its full run failed at step "+full.step+": "+full.sig.Message
		return
	default:
		cp.Status, cp.Reason = CheckpointInconclusive, "its full run didn't pass: "+full.reason
		return
	}
	for k := 1; k < n; k++ {
		r := e.runScenario(ctx, ref, prefix(ref.sc, k), true)
		switch r.status {
		case runHeld:
			cp.Checked = append(cp.Checked, k)
			continue
		case runCaught:
			cp.Checked = append(cp.Checked, k)
			for _, c := range r.catches {
				c.Step, c.StepID = k, ref.sc.Steps[k-1].ID
				cp.Catches = append(cp.Catches, c)
			}
			cp.Status = CheckpointCaught
			if k+1 < n {
				cp.Reason = fmt.Sprintf("prefixes %d to %d weren't run: the catch left state behind that every later run meets", k+1, n-1)
			}
			return
		case runFailed:
			cp.Discards = append(cp.Discards, PrefixDiscard{Step: k, Reason: "step " + r.step + " failed, though it passed in the full run: " + r.sig.Message})
		case runNotRun:
			cp.Status, cp.Reason = CheckpointInconclusive, fmt.Sprintf("prefixes %d to %d weren't run: %s", k, n-1, r.reason)
			return
		default:
			cp.Discards = append(cp.Discards, PrefixDiscard{Step: k, Reason: r.reason})
		}
		if e.dirty != "" {
			cp.Status = CheckpointInconclusive
			if k+1 < n {
				cp.Reason = fmt.Sprintf("prefixes %d to %d weren't run: %s", k+1, n-1, e.dirty)
			}
			return
		}
	}
	cp.Status = CheckpointHeld
	if len(cp.Discards) > 0 {
		cp.Status = CheckpointInconclusive
	}
}
