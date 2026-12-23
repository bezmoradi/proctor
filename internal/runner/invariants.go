package runner

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"proctor/internal/model"
)

const DirtyAtStart = "the start of the run"

const OnceNotice = "sampled once, without its eventually window, because it didn't hold at the last check; once it holds it waits its whole window again"

func (r *Runner) checkInvariants(ctx context.Context, runID string) (failed []StepResult, errored []string) {
	if r.failingInv == nil {
		r.failingInv = map[string]bool{}
	}
	for i, inv := range r.cfg.Invariants {
		if ctx.Err() != nil {
			return failed, errored
		}
		once := r.failingInv[inv.ID] && inv.Eventually != nil
		if once {
			inv.Eventually = nil
		}
		sr := r.step(ctx, model.InvariantRef(i), inv, StepResult{ID: inv.ID, Phase: model.InvariantsPhase}, r.baseVars(runID+"-invariants"), newHandleSet())
		if once {
			sr.Notice = OnceNotice
		}
		r.failingInv[inv.ID] = sr.Result != Pass
		if sr.Result != Pass {
			failed = append(failed, sr)
		}
		if sr.Result == Error || sr.Result == NotRun {
			errored = append(errored, inv.ID)
		}
	}
	return failed, errored
}

func (r *Runner) afterScenario(ctx context.Context, res *ScenarioResult, runID, dirty string) string {
	if len(r.cfg.Invariants) == 0 {
		return dirty
	}
	failed, errored := r.checkInvariants(ctx, runID)
	if ctx.Err() != nil {
		return dirty
	}
	res.InvariantsRan, res.FailedInvariants = true, failed
	if len(errored) > 0 {
		res.InvariantErrors = failed
		if dirty != "" {
			res.DirtySince = dirty
		}
		if res.Result == Pass {
			res.Result, res.Reason, res.Cause = Error, ReasonInvariantError, ""
			res.Message = fmt.Sprintf("the environment invariant %s couldn't be checked after this scenario, so whether it left state behind is unknown", strings.Join(errored, ", "))
		}
		if !slices.ContainsFunc(failed, func(f StepResult) bool { return f.Result == Fail }) {
			return ""
		}
		if dirty != "" {
			return dirty
		}
		return scenarioName(res)
	}
	if dirty != "" {
		res.DirtySince = dirty
		if len(failed) == 0 {
			return ""
		}
		return dirty
	}
	if len(failed) == 0 {
		return ""
	}
	res.LeftStateBehind = failed
	ids := make([]string, 0, len(failed))
	for _, f := range failed {
		ids = append(ids, f.ID)
	}
	note := fmt.Sprintf("the environment invariant %s didn't hold after this scenario, so it left state behind that later scenarios may meet", strings.Join(ids, ", "))
	if res.Result == Pass {
		res.Result, res.Reason, res.Cause, res.Message = Error, ReasonLeftStateBehind, "", note
	}
	return scenarioName(res)
}

func scenarioName(res *ScenarioResult) string {
	if res.Table != "" {
		return res.Table + "/" + res.ID
	}
	return res.ID
}
