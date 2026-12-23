package runner

import (
	"fmt"
	"runtime"
	"strings"

	"proctor/internal/model"
)

func osMessage(sc model.Scenario) string {
	list, err := model.OSValues(&sc.OS)
	if err != nil {
		return fmt.Sprintf("its os key can't be read (%v); this run is on %s", err, runtime.GOOS)
	}
	return fmt.Sprintf("runs only on %s (os); this run is on %s", strings.Join(list, " and "), runtime.GOOS)
}

func OSHeld(cfg *model.Config, specs []SpecFile) map[string]string {
	held := map[string]string{}
	if cfg == nil {
		return held
	}
	needed := map[string]bool{}
	need := func(steps []model.Step) {
		for _, st := range steps {
			if name, _, ok := model.SplitDo(st.Do); ok {
				needed[name] = true
			}
		}
	}
	need(cfg.Invariants)
	need(cfg.Fixtures.List())
	if cfg.IdentityCheck != nil {
		needed[cfg.IdentityCheck.Driver] = true
	}
	for _, rel := range cfg.Relations {
		needed[rel.Act.Driver] = true
		for _, sh := range rel.Shows {
			needed[sh.Driver] = true
		}
	}
	for name, dc := range cfg.Drivers {
		if dc.Official == model.OfficialFake || dc.PolicyFrom != "" {
			needed[name], needed[dc.PolicyFrom] = true, true
		}
	}
	skipped := map[string]bool{}
	for _, f := range specs {
		if f.Spec == nil {
			continue
		}
		for _, sc := range f.Spec.Scenarios {
			if sc.RunsOn(runtime.GOOS) {
				need(allSteps(sc))
				continue
			}
			for _, st := range allSteps(sc) {
				if name, _, ok := model.SplitDo(st.Do); ok {
					skipped[name] = true
				}
			}
		}
	}
	for name := range skipped {
		if _, declared := cfg.Drivers[name]; declared && !needed[name] {
			held[name] = ReasonOSNotListed
		}
	}
	return held
}

func (o *Outcome) OnlyOSNotListed(parts []Part) bool {
	s := o.Summary
	if o.ExitCode != ExitError || o.Aborted || len(o.Violations) > 0 || s.Failed > 0 || s.Errors > 0 || s.Passed == 0 || s.NotRun == 0 || o.LogSecrets.failed() || o.LogSecrets.errored() {
		return false
	}
	for _, p := range parts {
		if p.Code != 0 {
			return false
		}
	}
	for _, sc := range o.Scenarios {
		if sc.Result == NotRun && sc.Reason != ReasonOSNotListed {
			return false
		}
	}
	return true
}

func OSNotListed(o *Outcome) int {
	n := 0
	for _, sc := range o.Scenarios {
		if sc.Result == NotRun && sc.Reason == ReasonOSNotListed {
			n++
		}
	}
	return n
}
