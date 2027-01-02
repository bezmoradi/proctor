package integrity

import (
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"

	"proctor/internal/model"
)

const (
	stillShownRule = "EXE-21"
	wholeCountRule = "EXE-22"
)

var longRecords = []string{model.FakeHTTP, model.FakeWS, model.FakeMCP}

func (r *Report) checkHints(p string, sc *model.Scenario, c *model.Config) {
	var before []stepAt
	for _, at := range stepsOf(p, sc) {
		where := fmt.Sprintf("%s (%s)", at.label, at.step.ID)
		r.checkStillShown(p, where, before, at.step, c)
		r.checkWholeCount(p, where, at.step, c)
		before = append(before, at)
	}
}

func (r *Report) checkStillShown(p, where string, before []stepAt, st *model.Step, c *model.Config) {
	if st.Eventually == nil || !readsScreen(st, c) {
		return
	}
	acted := false
	for _, at := range slices.Backward(before) {
		earlier := at.step
		switch {
		case earlier.Do != st.Do:
			acted = true
			continue
		case earlier.On != st.On:
			continue
		case acted && earlier.Never == nil && addsNothing(st.Expect, earlier.Expect):
			r.warn(stillShownRule, p, where, "contains", earlier.ID, fmt.Sprintf("waits until the screen shows what step %s already found there, so it can pass at once, on the screen from before the steps in between; look also for something only they bring about, or claim that something from before is gone (excludes)", earlier.ID))
		}
		return
	}
}

func readsScreen(st *model.Step, c *model.Config) bool {
	driver, op, _ := model.SplitDo(st.Do)
	return c.Drivers[driver].Official == "cli" && op == "screen"
}

func addsNothing(later, earlier *model.Expect) bool {
	if later == nil || earlier == nil || len(later.Contains) == 0 {
		return false
	}
	for k, want := range later.Contains {
		texts, _, quant, ok := model.ContainsTexts(want)
		shown, _, shownQuant, _ := model.ContainsTexts(earlier.Contains[k])
		if !ok || quant != shownQuant || slices.ContainsFunc(texts, func(t string) bool {
			return !slices.ContainsFunc(shown, func(s string) bool { return strings.Contains(s, t) })
		}) {
			return false
		}
	}
	for k, want := range later.Equal {
		if was, claimed := earlier.Equal[k]; !claimed || !reflect.DeepEqual(was, want) {
			return false
		}
	}
	return len(later.Checks()) == len(later.Contains)+len(later.Equal)
}

func (r *Report) checkWholeCount(p, where string, st *model.Step, c *model.Config) {
	driver, op, _ := model.SplitDo(st.Do)
	mode := model.FakeMode(c, driver)
	with, _ := st.With.(map[string]any)
	if op != "received" || !slices.Contains(longRecords, mode) || with["after"] != nil {
		return
	}
	for _, o := range outcomes(st) {
		if o.ex == nil || !slices.ContainsFunc(o.ex.Checks(), func(k model.Check) bool { return k.Path == "$.count" }) {
			continue
		}
		instead := "save $.last_seq in a received step before the act, and give it as after"
		if slices.ContainsFunc(slices.Collect(maps.Values(st.Save)), func(from model.SaveFrom) bool { return from.From == "$.last_seq" }) {
			instead = "this step only marks where the scenario starts, so claim present: [$.last_seq], which always holds"
		}
		r.warn(wholeCountRule, p, where, "$.count", driver, fmt.Sprintf("claims $.count of everything %s received since it started; after other scenarios on the same instance, too many entries, or one that was cut short, can keep the count from being judged, and the step then fails: %s", driver, instead))
		return
	}
}
