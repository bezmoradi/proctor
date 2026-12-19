package discover

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"go.yaml.in/yaml/v3"

	"proctor/internal/model"
	"proctor/internal/runner"
)

const (
	VerdictAsExpected     = "as_expected"
	VerdictCounterexample = "counterexample"
	VerdictInconclusive   = "inconclusive"

	faultStepID = "discover-fault"
	faultHandle = "discover_fault"
)

type FaultsOutcome struct {
	Ran             int             `json:"ran"`
	AsExpected      int             `json:"as_expected"`
	Counterexamples int             `json:"counterexamples"`
	Discarded       int             `json:"discarded"`
	NotRun          int             `json:"not_run"`
	Runs            []FaultRun      `json:"runs"`
	Replayed        []FaultReplayed `json:"replayed,omitempty"`
	Promoted        []FaultPromoted `json:"promoted,omitempty"`
}

type FaultRun struct {
	Fault         string     `json:"fault"`
	Driver        string     `json:"driver"`
	Expect        string     `json:"expect"`
	Scenario      string     `json:"scenario"`
	Specification string     `json:"specification"`
	Step          string     `json:"step"`
	Status        string     `json:"status"`
	Verdict       string     `json:"verdict"`
	Assertion     *Assertion `json:"assertion,omitempty"`
	Reason        string     `json:"reason,omitempty"`
}

type FaultReplayed struct {
	Fault     string     `json:"fault"`
	Scenario  string     `json:"scenario"`
	Status    string     `json:"status"`
	Reason    string     `json:"reason,omitempty"`
	Assertion *Assertion `json:"assertion,omitempty"`
}

type FaultPromoted struct {
	Fault    string `json:"fault"`
	Scenario string `json:"scenario"`
	File     string `json:"file"`
	Rerun    string `json:"rerun"`
	Reason   string `json:"reason,omitempty"`
}

func faultStep(sc *model.Scenario, f model.Fault) (string, error) {
	op, args := "fail", &f.Fail
	if f.Respond.Kind != 0 {
		op, args = "respond", &f.Respond
	}
	if args.Kind != yaml.MappingNode {
		return "", fmt.Errorf("fault %s: %s isn't a mapping", f.ID, op)
	}
	id, as := faultStepID, faultHandle
	for n := 1; stepTaken(sc, id, as); n++ {
		id, as = fmt.Sprintf("%s-%d", faultStepID, n), fmt.Sprintf("%s_%d", faultHandle, n)
	}
	str := func(v string) *yaml.Node { return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: v} }
	mapping := func(kv ...*yaml.Node) *yaml.Node { return &yaml.Node{Kind: yaml.MappingNode, Content: kv} }
	active := mapping(str("equal"), mapping(str("$.active"), &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!bool", Value: "true"}))
	return flow(mapping(str("id"), str(id), str("do"), str(f.Driver+"."+op), str("as"), str(as), str("with"), copyNode(args), str("expect"), active)), nil
}

func stepTaken(sc *model.Scenario, id, as string) bool {
	for _, list := range [][]model.Step{sc.Setup, sc.Steps, sc.Cleanup, sc.Teardown} {
		for _, st := range list {
			if st.ID == id || st.As == as {
				return true
			}
		}
	}
	return false
}

func (e *engine) runFaults() {
	faults := e.p.Campaign.Faults
	if faults == nil {
		return
	}
	fo := &FaultsOutcome{Runs: []FaultRun{}}
	e.out.Faults = fo
	for _, f := range faults {
		for _, id := range f.Scenarios {
			fr := FaultRun{Fault: f.ID, Driver: f.Driver, Expect: f.Expect, Scenario: id}
			ref, ok := e.scenarios[id]
			if !ok {
				fr.Status, fr.Reason = rowDiscarded, "no listed specification has a scenario "+id
			} else {
				fr.Specification = ref.path
				step, err := faultStep(ref.sc, f)
				if err != nil {
					fr.Status, fr.Reason = rowDiscarded, err.Error()
				} else {
					res := e.runFault(ref, step)
					fr.Step = step
					fr.Status, fr.Reason = res.status, res.reason
					if res.status == rowFailed {
						fr.Assertion = &res.sig
					}
				}
			}
			fr.Verdict, fr.Reason = faultVerdict(fr)
			fo.add(fr)
			e.note("fault %s on %s: %s, %s", f.ID, id, fr.Status, fr.Verdict)
		}
	}
}

func faultVerdict(fr FaultRun) (string, string) {
	switch {
	case fr.Status == rowPassed && fr.Expect == model.FaultExpectFail:
		return VerdictCounterexample, "the scenario passed with the fault, so nothing it checks noticed the fault"
	case fr.Status == rowFailed && fr.Expect == model.FaultExpectPass:
		return VerdictCounterexample, "the scenario failed with the fault, which it must pass with"
	case fr.Status == rowPassed, fr.Status == rowFailed:
		return VerdictAsExpected, ""
	}
	return VerdictInconclusive, fr.Reason
}

func (fo *FaultsOutcome) add(fr FaultRun) {
	switch fr.Status {
	case rowPassed, rowFailed:
		fo.Ran++
	case rowNotRun:
		fo.NotRun++
	default:
		fo.Discarded++
	}
	switch fr.Verdict {
	case VerdictAsExpected:
		fo.AsExpected++
	case VerdictCounterexample:
		fo.Counterexamples++
	}
	fo.Runs = append(fo.Runs, fr)
}

func (e *engine) runFault(ref scenarioRef, stepText string) rowResult {
	if e.stop != "" || e.wall.Err() != nil {
		return rowResult{status: rowNotRun, reason: e.notRunReason()}
	}
	var step model.Step
	if err := yaml.Unmarshal([]byte(stepText), &step); err != nil {
		return rowResult{status: rowDiscarded, reason: "the fault's step doesn't parse: " + err.Error()}
	}
	sc := *ref.sc
	sc.Steps = append([]model.Step{step}, ref.sc.Steps...)
	spec := *ref.spec
	spec.Scenarios = []model.Scenario{sc}
	run, err := e.p.Run(e.wall, e.dir, e.env, e.base, []runner.SpecFile{{Path: ref.path, Spec: &spec}}, true)
	if err != nil {
		if se, ok := errors.AsType[*runner.SetupError](err); ok && (se.ExitCode == runner.ExitInvalid || se.ExitCode == runner.ExitIntegrity) {
			return rowResult{status: rowDiscarded, refused: true, reason: "refused by the drivers' checks: " + strings.Join(se.Msgs, "; ")}
		}
		e.stop = "the scenarios with a fault couldn't run: " + err.Error()
		return rowResult{status: rowNotRun, reason: e.stop}
	}
	for _, r := range run.Scenarios {
		if r.ID == sc.ID {
			return e.judge(r)
		}
	}
	return rowResult{status: rowDiscarded, reason: "the run reported no result for it"}
}

func (fo *FaultsOutcome) result() keyResult {
	if fo == nil || fo.Runs == nil {
		return keyResult{}
	}
	k := keyResult{found: fo.Counterexamples}
	k.summary = fmt.Sprintf("ran %d of %d scenario(s) with a fault: %d as expected, %d counterexample(s)", fo.Ran, len(fo.Runs), fo.AsExpected, fo.Counterexamples)
	for _, fr := range fo.Runs {
		if fr.Verdict == VerdictInconclusive {
			k.inconclusive = append(k.inconclusive, fmt.Sprintf("fault %s on scenario %s: %s", fr.Fault, fr.Scenario, fr.Reason))
		}
	}
	if fo.Ran == 0 {
		k.inconclusive = append(k.inconclusive, "faults: no scenario with a fault ran to a pass or a failure")
	}
	return k
}

func (fo *FaultsOutcome) replayCounts() (int, int) {
	if fo == nil {
		return 0, 0
	}
	repro, discarded := 0, 0
	for _, r := range fo.Replayed {
		switch r.Status {
		case Reproduces:
			repro++
		case ReplayDiscarded:
			discarded++
		}
	}
	return repro, discarded
}

func (e *engine) replayFault(fr FaultRun) FaultReplayed {
	out := FaultReplayed{Fault: fr.Fault, Scenario: fr.Scenario}
	ref, ok := e.scenarios[fr.Scenario]
	if !ok {
		out.Status, out.Reason = ReplayDiscarded, "no listed specification has a scenario "+fr.Scenario
		return out
	}
	res := e.runFault(ref, fr.Step)
	again := FaultRun{Expect: fr.Expect, Status: res.status, Reason: res.reason}
	verdict, reason := faultVerdict(again)
	if res.status == rowFailed {
		out.Assertion = &res.sig
	}
	switch {
	case verdict == VerdictInconclusive:
		out.Status, out.Reason = ReplayDiscarded, reason
	case verdict == VerdictCounterexample && (fr.Assertion == nil || res.sig.same(*fr.Assertion)):
		out.Status = Reproduces
	case verdict == VerdictCounterexample:
		out.Status, out.Reason = DoesNotReproduce, "another assertion failed"
	default:
		out.Status = DoesNotReproduce
	}
	return out
}

func (e *engine) replayFaults() {
	if len(e.p.ReplayFaults) == 0 {
		return
	}
	fo := &FaultsOutcome{Runs: []FaultRun{}}
	e.out.Faults = fo
	for _, fr := range e.p.ReplayFaults {
		rp := e.replayFault(fr)
		fo.Replayed = append(fo.Replayed, rp)
		e.note("replayed fault %s on %s: %s", fr.Fault, fr.Scenario, rp.Status)
		if rp.Status == Reproduces {
			fo.add(fr)
		}
	}
}

type promotedFault struct {
	Specification string    `yaml:"specification"`
	Scenario      string    `yaml:"scenario"`
	Fault         string    `yaml:"fault"`
	Expect        string    `yaml:"expect"`
	Step          yaml.Node `yaml:"step"`
}

func (e *engine) promoteFaults() {
	fo := e.out.Faults
	if e.p.Promote == "" || fo == nil {
		return
	}
	for _, fr := range fo.Runs {
		if fr.Verdict != VerdictCounterexample {
			continue
		}
		pr := FaultPromoted{Fault: fr.Fault, Scenario: fr.Scenario, File: filepath.Join(e.p.Promote, "fault-"+fr.Fault+"-"+fr.Scenario+".yaml")}
		if err := writePromotedFault(fr, pr.File); err != nil {
			pr.Rerun, pr.Reason = ReplayDiscarded, err.Error()
		} else {
			res := e.rerunPromotedFault(fr, pr.File)
			pr.Rerun, pr.Reason = res.Status, res.Reason
		}
		fo.Promoted = append(fo.Promoted, pr)
		e.note("promoted fault %s on %s to %s; its rerun from the file: %s", fr.Fault, fr.Scenario, pr.File, pr.Rerun)
	}
}

func writePromotedFault(fr FaultRun, file string) error {
	var doc yaml.Node
	if err := yaml.Unmarshal([]byte(fr.Step), &doc); err != nil || len(doc.Content) != 1 {
		return fmt.Errorf("the fault's step doesn't parse: %v", err)
	}
	data, err := encodeYAML(promotedFault{Specification: fr.Specification, Scenario: fr.Scenario, Fault: fr.Fault, Expect: fr.Expect, Step: *doc.Content[0]})
	if err != nil {
		return err
	}
	return writeNew(file, data)
}

func (e *engine) rerunPromotedFault(fr FaultRun, file string) FaultReplayed {
	data, err := os.ReadFile(file)
	if err != nil {
		return FaultReplayed{Status: ReplayDiscarded, Reason: err.Error()}
	}
	var pf promotedFault
	if err := yaml.Unmarshal(data, &pf); err != nil {
		return FaultReplayed{Status: ReplayDiscarded, Reason: "the promoted file doesn't parse: " + err.Error()}
	}
	if pf.Scenario != fr.Scenario || pf.Fault != fr.Fault || pf.Step.Kind != yaml.MappingNode {
		return FaultReplayed{Status: ReplayDiscarded, Reason: "the promoted file doesn't hold the fault's step for scenario " + fr.Scenario}
	}
	again := fr
	again.Step = flow(&pf.Step)
	return e.replayFault(again)
}
