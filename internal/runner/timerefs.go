package runner

import (
	"sort"

	"proctor/internal/expr"
	"proctor/internal/model"
)

func timeRefs(steps []model.Step) []string {
	seen := map[string]bool{}
	for _, st := range steps {
		for _, v := range []any{st.With, st.Expect, st.ExpectOneOf, st.Retry} {
			for _, n := range refsIn(v) {
				if expr.IsTime(n) {
					seen[n] = true
				}
				if h, err := expr.ParseHMAC(n); err == nil && expr.IsHMAC(n) {
					for _, p := range h.Parts {
						if expr.IsTime(p.Ref) {
							seen[p.Ref] = true
						}
					}
				}
			}
		}
	}
	out := make([]string, 0, len(seen))
	for n := range seen {
		out = append(out, n)
	}
	sort.Strings(out)
	return out
}

func noteTime(res *ScenarioResult, sc model.Scenario, vars expr.Vars) {
	now, ok := vars[expr.TimeKey].(expr.Instant)
	if ok && len(timeRefs(allSteps(sc))) > 0 {
		res.TimeNow = now.String()
	}
}

func timeValues(vars expr.Vars, names []string) map[string]any {
	out := map[string]any{}
	for _, n := range names {
		if v, err := vars.Value("${" + n + "}"); err == nil {
			out[n] = v
		}
	}
	return out
}
