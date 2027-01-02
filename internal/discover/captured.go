package discover

import (
	"fmt"
	"slices"
	"strings"

	"proctor/internal/model"
	"proctor/internal/runner"
)

const cantTell = ", so whether it still fails can't be told"

func (e *engine) capturedInRow(r *tableRef, rw *row, invariant string, a Assertion) string {
	if invariant != "" || a.OnLog() {
		return e.capturedOutside(invariant, a)
	}
	steps, ok := e.stepsOf(r, rw)
	if !ok {
		return ""
	}
	return capturedIn(steps, "table "+r.table.ID, a)
}

func (e *engine) capturedOutside(id string, a Assertion) string {
	if a.OnLog() {
		if e.base.Config.AppLogs == nil {
			return "the configuration has no app_logs now" + cantTell
		}
		return ""
	}
	i := slices.IndexFunc(e.base.Config.Invariants, func(st model.Step) bool { return st.ID == id })
	if i < 0 {
		return "the configuration has no invariant " + id + " now" + cantTell
	}
	return capturedBy(&e.base.Config.Invariants[i], "invariant "+id, a)
}

func (e *engine) stepsOf(r *tableRef, rw *row) ([]model.Step, bool) {
	rep := e.loadSpec(r, []*row{rw})
	if rep.ExitCode() != 0 {
		return nil, false
	}
	for _, sf := range specAt(rep.Specs, r.spec) {
		for i := range sf.Spec.Scenarios {
			if sf.Spec.Scenarios[i].ID == rw.id {
				return sf.Spec.Scenarios[i].Steps, true
			}
		}
	}
	return nil, false
}

func capturedIn(steps []model.Step, where string, a Assertion) string {
	i := slices.IndexFunc(steps, func(st model.Step) bool { return st.ID == a.Step })
	if i < 0 {
		return where + " has no step " + a.Step + " now" + cantTell
	}
	return capturedBy(&steps[i], "step "+a.Step, a)
}

func capturedBy(st *model.Step, where string, a Assertion) string {
	if claims(st, a) {
		return ""
	}
	return where + " no longer claims " + a.Label() + cantTell
}

func claims(st *model.Step, a Assertion) bool {
	switch a.Kind {
	case runner.KindSecretScan:
		return true
	case "save":
		name, _, _ := strings.Cut(a.Target, " = ")
		s, saved := st.Save[name]
		return saved && (strings.Contains(s.From, "${") || a.Target == runner.SaveTarget(name, s.From, s.Capture))
	}
	for i := range st.ExpectOneOf {
		if target, ok := strings.CutPrefix(a.Target, fmt.Sprintf("expect_one_of[%d] ", i)); ok {
			return claimsIn(&st.ExpectOneOf[i], a.Kind, target, a.Claim)
		}
	}
	return st.Expect != nil && claimsIn(st.Expect, a.Kind, a.Target, a.Claim)
}

func claimsIn(ex *model.Expect, kind, target string, claim *int) bool {
	switch kind {
	case "present":
		return claim == nil && slices.Contains(ex.Present, target)
	case "absent":
		return claim == nil && slices.Contains(ex.Absent, target)
	case "any":
		return holdsClaim(ex.Any, target, claim)
	case "none":
		return holdsClaim(ex.None, target, claim)
	case "count":
		return holdsClaim(ex.Counts, target, claim)
	case "contains":
		v, ok := ex.Contains[target]
		texts, multi, _, isText := model.ContainsTexts(v)
		return ok && isText && claimAt(claim, multi, len(texts))
	case "excludes":
		v, ok := ex.Excludes[target]
		texts, multi, isText := model.Exclusions(v)
		return ok && isText && claimAt(claim, multi, len(texts))
	case "keys":
		return holdsPath(ex.Keys, target, claim)
	case "unordered":
		return holdsPath(ex.Unordered, target, claim)
	}
	return holdsPath(map[string]map[string]any{
		"equal": ex.Equal, "length": ex.Length, "matches": ex.Matches, "differs": ex.Differs, "at_least": ex.AtLeast, "at_most": ex.AtMost,
	}[kind], target, claim)
}

func holdsPath[T any](m map[string]T, target string, claim *int) bool {
	_, ok := m[target]
	return ok && claim == nil
}

func holdsClaim[T any](m map[string]model.Claims[T], target string, claim *int) bool {
	c, ok := m[target]
	return ok && claimAt(claim, c.Multi, len(c.List))
}

func claimAt(claim *int, multi bool, n int) bool {
	if !multi {
		return claim == nil
	}
	return claim != nil && *claim >= 0 && *claim < n
}

func unjudgedSteps(sc runner.ScenarioResult) []string {
	var out []string
	for _, st := range sc.Steps {
		if st.Phase == runner.PhaseVerification && (st.Result == runner.NotRun || st.AfterSkippedAct) {
			out = append(out, st.ID)
		}
	}
	return out
}

func notJudged(invariant string, a Assertion, unjudged []string) string {
	step := a.Step
	if len(unjudged) > 0 && (invariant != "" || a.OnLog()) {
		step = unjudged[0]
	}
	if !slices.Contains(unjudged, step) {
		return ""
	}
	return "another assertion failed before step " + step + ", which wasn't judged" + cantTell
}
