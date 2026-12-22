package protdiff

import (
	"fmt"

	"github.com/bezmoradi/proctor/protocol/duration"
	"proctor/internal/model"
)

func compareFixtures(b, h *model.Config) ([]Weakening, []ExpectationChange) {
	var ws []Weakening
	var es []ExpectationChange
	bs, hs := b.Fixtures.List(), h.Fixtures.List()
	head := map[string]model.Step{}
	for _, st := range hs {
		head[st.ID] = st
	}
	base := map[string]bool{}
	for _, st := range bs {
		base[st.ID] = true
		d := &stepDiff{scenario: model.FixturesPhase, step: st.ID, bc: b, hc: h}
		if hst, ok := head[st.ID]; ok {
			d.compare(st, hst, false)
		} else {
			d.weaken("fixture_removed", 0, "a fixture step was removed; every scenario of each instance now starts from another state, without the values and credentials it saved")
		}
		ws = append(ws, d.ws...)
		es = append(es, d.es...)
	}
	for _, st := range hs {
		if base[st.ID] {
			continue
		}
		es = append(es, ExpectationChange{Scenario: model.FixturesPhase, Step: st.ID, What: "fixture", From: "(none)", To: invariantText(st)})
		ws = append(ws, addedStepWaivers(model.FixturesPhase, st, "the fixture step is added")...)
	}
	bsc, hsc := &model.Scenario{Steps: bs}, &model.Scenario{Steps: hs}
	bm, border := indexSteps(bsc)
	hm, horder := indexSteps(hsc)
	ws = append(ws, stepsReordered(model.FixturesPhase, hsc, bm, border, hm, horder)...)
	if bt, ht := refreshText(b.Fixtures), refreshText(h.Fixtures); bt != ht {
		es = append(es, ExpectationChange{Scenario: model.FixturesPhase, What: "fixtures.refresh", From: bt, To: ht})
	}
	return ws, es
}

func refreshText(f *model.Fixtures) string {
	if !f.Refreshes() {
		return "(none)"
	}
	m, err := f.Refresh.Margin()
	if err != nil {
		return fmt.Sprintf("before_expiry %q", f.Refresh.BeforeExpiry)
	}
	return "before_expiry " + duration.Format(m)
}
