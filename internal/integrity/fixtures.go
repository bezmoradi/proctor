package integrity

import (
	"fmt"
	"maps"
	"slices"

	"proctor/internal/expr"
	"proctor/internal/model"
)

const (
	fixtureRule = "FIX-09"
	refreshRule = "FIX-10"
)

func fixtureAts(c *model.Config) []stepAt {
	steps := c.Fixtures.List()
	out := make([]stepAt, 0, len(steps))
	for j := range steps {
		out = append(out, stepAt{ref: model.FixtureRef(j), step: &c.Fixtures.Steps[j], label: fmt.Sprintf("fixtures.steps[%d]", j), setup: true})
	}
	return out
}

func fixtureScenario() *model.Scenario { return &model.Scenario{ID: model.FixturesPhase} }

func (r *Report) validateFixtures(c *model.Config) {
	f := c.Fixtures
	if f == nil {
		return
	}
	p := r.ConfigPath
	if len(f.Steps) == 0 {
		r.add(Invalid, fixtureRule, p, "fixtures.steps lists nothing; list the steps that prepare what every scenario of an instance uses, or remove fixtures")
	}
	ids, saved := map[string]bool{}, map[string]bool{}
	minted := map[string]string{}
	sc := fixtureScenario()
	r.fixtures = true
	defer func() { r.fixtures = false }()
	for _, at := range fixtureAts(c) {
		st := at.step
		r.validateStep(p, at, sc, c, ids, saved, false)
		where := fmt.Sprintf("%s (%s)", at.label, st.ID)
		if st.As != "" || len(c.HandlesOf(st)) > 0 {
			r.add(Invalid, fixtureRule, p, "%s: a fixture can't open or use a handle (as, on); fixtures run once per instance, outside every scenario, and each scenario's handles are its own; open the handle in the scenarios that use it", where)
		}
		for _, id := range c.IdentitiesOf(st) {
			if c.Identities[id.Name].Minted && minted[id.Name] == "" {
				r.add(Invalid, mintedRule, p, "%s: identity %q is minted, but no earlier fixture step saves its credential; save it with secret: true and credential_for: %s in an earlier fixture step", id.In(where), id.Name, id.Name)
			}
		}
		for _, name := range slices.Sorted(maps.Keys(st.Save)) {
			sv := st.Save[name]
			if sv.CredentialFor == "" {
				continue
			}
			id, declared := c.Identities[sv.CredentialFor]
			switch {
			case !declared:
				r.add(Invalid, mintedRule, p, "%s: save %s: credential_for names identity %q, which proctor.yaml doesn't declare; declare it under identities with minted: true, or name a declared one", where, name, sv.CredentialFor)
			case !id.Minted:
				r.add(Invalid, mintedRule, p, "%s: save %s: identity %q isn't minted, so its credential comes from the binding; declare it with minted: true in proctor.yaml to take its credential from this fixture", where, name, sv.CredentialFor)
			}
			if !sv.Secret {
				r.add(Invalid, mintedRule, p, "%s: save %s: a credential must be saved with secret: true, so that Proctor hides it everywhere it writes", where, name)
			}
			if prev := minted[sv.CredentialFor]; prev != "" {
				r.add(Invalid, mintedRule, p, "%s: save %s: identity %q's credential is already saved %s; each minted identity has one source, so declare another minted identity for a second credential", where, name, sv.CredentialFor, prev)
				continue
			}
			minted[sv.CredentialFor] = fmt.Sprintf("as %s by %s", name, where)
		}
		for name := range st.Save {
			saved[name] = true
		}
	}
	r.validateRefresh(c)
}

func (r *Report) validateRefresh(c *model.Config) {
	if !c.Fixtures.Refreshes() {
		return
	}
	p := r.ConfigPath
	if _, err := c.Fixtures.Refresh.Margin(); err != nil {
		r.add(Invalid, refreshRule, p, "%v", err)
	}
	if len(c.FixtureCredentials()) == 0 {
		r.add(Invalid, refreshRule, p, "fixtures.refresh: no fixture step saves a credential (credential_for), so there is nothing to refresh; remove refresh, or save the credential a fixture obtains with secret: true and credential_for: <minted identity>")
	}
}

func (r *Report) checkFixtureRef(p, where, name string, saved map[string]bool, c *model.Config) {
	v := expr.FixtureName(name)
	fs, ok := c.FixtureSaves()[v]
	switch {
	case !expr.VarName(v):
		r.add(Invalid, "EXE-02", p, "%s: ${%s} isn't a fixture reference; write ${%s<name>}, where <name> is a value a fixture step saves", where, name, expr.FixturePrefix)
	case !ok && c.Fixtures == nil:
		r.add(Invalid, fixtureRule, p, "%s: ${%s}: proctor.yaml has no fixtures, so nothing saves %s; add a fixture step that saves it, or use a value the scenario saves", where, name, v)
	case !ok:
		r.add(Invalid, fixtureRule, p, "%s: ${%s}: no fixture step saves %s; save it in a fixture step, or correct the name", where, name, v)
	case r.fixtures && !saved[v]:
		r.add(Invalid, fixtureRule, p, "%s: ${%s} is saved only by fixture step %s, which runs later; a fixture step can use only what an earlier one saves", where, name, fs.StepID)
	}
}

func (r *Report) checkScenarioSavesFixtureCredential(p, where, name, identity string, c *model.Config) bool {
	src, ok := c.FixtureCredentials()[identity]
	if !ok {
		return false
	}
	r.add(Invalid, mintedRule, p, "%s: save %s: identity %q's credential is already saved by fixture step %s, as %s, for every scenario; each minted identity has one source, so declare another minted identity for a credential this scenario obtains", where, name, identity, src.Step, src.Save)
	return true
}

func (r *Report) applyFixtureInfo(c *model.Config, info map[model.StepRef]model.StepInfo, used map[string]map[string]bool) {
	ats := fixtureAts(c)
	if len(ats) == 0 {
		return
	}
	p := r.ConfigPath
	for _, at := range ats {
		driver, _, _ := model.SplitDo(at.step.Do)
		for _, k := range info[at.ref].Uses {
			use(used, c.PolicyGroup(driver), k)
		}
	}
	r.fixtures = true
	ds := r.describeSteps(p, fixtureScenario(), ats, info, c)
	r.fixtures = false
	markShowsUses(ds, c, used, false)
	r.checkRunScoped(p, "fixtures", ds, c, false, nil, map[relationKey]bool{})
}

func (r *Report) checkFixturesExercised(c *model.Config, info map[model.StepRef]model.StepInfo) {
	if len(c.Fixtures.List()) == 0 {
		return
	}
	verified := map[string]bool{}
	for _, sf := range r.Specs {
		for _, sc := range sf.Spec.Scenarios {
			for i := range sc.Steps {
				if key, _, ok := operation(&sc.Steps[i]); ok {
					verified[key] = true
				}
			}
		}
	}
	reported := map[string]bool{}
	for i := range c.Fixtures.Steps {
		st := &c.Fixtures.Steps[i]
		key, desc, ok := operation(st)
		if !ok || verified[key] || reported[key] || info[model.FixtureRef(i)].Kind == kindCompute {
			continue
		}
		reported[key] = true
		r.add(Invalid, "FIX-08", r.ConfigPath, "fixture step %s uses %s, but no verification step in the set exercises that operation with that outcome; a defect in it would be reported only as a failed fixture, so add a scenario that checks it",
			st.ID, desc)
	}
}
