package integrity

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	"proctor/internal/expr"
	"proctor/internal/model"
)

const ownIDRule = "EXE-20"

func sendsRunID(st *model.Step) bool {
	names, err := references(st.With)
	return err == nil && slices.Contains(names, expr.RunID)
}

func (r *Report) checkOwnID(p string, at stepAt, sc *model.Scenario) {
	id := sc.ID
	if sc.Case != nil {
		id = sc.Case.RunScope
	}
	where := fmt.Sprintf("%s (%s)", at.label, at.step.ID)
	for _, o := range outcomes(at.step) {
		if !o.required || o.ex == nil {
			continue
		}
		for _, k := range slices.Sorted(maps.Keys(o.ex.Contains)) {
			texts, _, _, _ := model.ContainsTexts(o.ex.Contains[k])
			for _, t := range texts {
				if t != "" && strings.Contains(id, t) {
					r.warn(ownIDRule, p, where+o.at, k, t, fmt.Sprintf("contains of %s looks for %q, which is part of the id %s, and the scenario sends ${run.id}, which ends with that id; where what it sent is shown, such as on a screen that echoes it, the text is there before the application says anything, so this passes at once; look for a text that the id doesn't hold, give the scenario another id, or send a ${uuid.<label>} instead", k, t, id))
				}
			}
		}
	}
}
