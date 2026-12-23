package protdiff

import (
	"fmt"
	"maps"
	"slices"

	"proctor/internal/model"
)

const (
	officialDynamoDB = "dynamodb"
	conditionKind    = "condition_weakened"
)

func compareConditions(id string, b, h *model.Scenario, bc, hc *model.Config) []Weakening {
	if bc == nil || hc == nil {
		return nil
	}
	bm, border := indexSteps(b)
	hm, _ := indexSteps(h)
	var out []Weakening
	for _, sid := range border {
		hl, ok := hm[sid]
		if !ok {
			continue
		}
		bs, hs := bm[sid].step, hl.step
		_, bOK := conditionalWrite(bs.Do, bc)
		hOp, hOK := conditionalWrite(hs.Do, hc)
		if !bOK || !hOK {
			continue
		}
		was, had := withKey(bs.With, "condition")
		if !had {
			continue
		}
		scenario := id
		if (bm[sid].teardown || hl.teardown) && h.Case != nil {
			scenario = "table " + h.Case.Label()
		}
		add := func(format string, args ...any) {
			out = append(out, Weakening{Scenario: scenario, Step: sid, Kind: conditionKind, Detail: fmt.Sprintf(format, args...)})
		}
		now, has := withKey(hs.With, "condition")
		if !has {
			add("the condition %s of %s was removed, so %s", canonical(was), bs.Do, unguarded(hOp))
			continue
		}
		wasM, wasObject := was.(map[string]any)
		nowM, nowObject := now.(map[string]any)
		if !wasObject || !nowObject {
			if canonical(was) != canonical(now) {
				add("the condition of %s changed from %s to %s, which can't be shown to be as strict; judge whether %s still acts only on the item the scenario meant", bs.Do, canonical(was), canonical(now), hs.Do)
			}
			continue
		}
		for _, attr := range slices.Sorted(maps.Keys(wasM)) {
			v, kept := nowM[attr]
			switch {
			case !kept:
				add("condition attribute %s (%s) of %s was removed, so %s now acts on the item whatever %s holds", attr, canonical(wasM[attr]), bs.Do, hs.Do, attr)
			case canonical(v) != canonical(wasM[attr]):
				add("condition attribute %s of %s changed from %s to %s, which can't be shown to be as strict; judge whether %s still acts only on the item the scenario meant", attr, bs.Do, canonical(wasM[attr]), canonical(v), hs.Do)
			}
		}
	}
	return out
}

func conditionalWrite(do string, c *model.Config) (string, bool) {
	driver, op, ok := model.SplitDo(do)
	if !ok {
		return "", false
	}
	d, declared := c.Drivers[driver]
	if !declared || d.Repository() || d.Official != officialDynamoDB || op != "update" && op != "delete" {
		return "", false
	}
	return op, true
}

func withKey(with any, key string) (any, bool) {
	m, ok := with.(map[string]any)
	if !ok {
		return nil, false
	}
	v, ok := m[key]
	return v, ok
}

func unguarded(op string) string {
	if op == "delete" {
		return "the delete now removes the item whatever it holds, and passes when the item is missing"
	}
	return "the update now writes the item whatever it holds"
}
