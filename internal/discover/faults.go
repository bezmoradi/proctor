package discover

import (
	"cmp"
	"fmt"
	"os"
	"slices"
	"strings"

	"go.yaml.in/yaml/v3"

	"github.com/bezmoradi/proctor/protocol/plural"
	"proctor/internal/expr"
	"proctor/internal/model"
	"proctor/internal/runner"
)

const (
	VerdictAsExpected     = "as_expected"
	VerdictCounterexample = "counterexample"
	VerdictUnexercised    = "unexercised"
	VerdictInconclusive   = "inconclusive"

	faultStepID   = "discover-fault"
	faultHandle   = "discover_fault"
	faultMark     = "discover_fault_mark"
	faultSavedID  = "discover_fault_id"
	firedSuffix   = "-fired"
	lastSeq       = "$.last_seq"
	controlID     = "$.id"
	neverFired    = "the fake recorded nothing the fault changed after the fault was set, so the fault never fired and the run says nothing about it"
	controlFailed = "the scenario didn't pass without the fault, so a run with it can't be judged: "
	controlNotRun = "the scenario's control run without the fault didn't run, so the fault wasn't tried: "
)

type FaultsOutcome struct {
	Ran             int            `json:"ran"`
	AsExpected      int            `json:"as_expected"`
	Counterexamples int            `json:"counterexamples"`
	Unexercised     int            `json:"unexercised"`
	Discarded       int            `json:"discarded"`
	NotRun          int            `json:"not_run"`
	Controls        []FaultControl `json:"controls"`
	Runs            []FaultRun     `json:"runs"`
}

type FaultControl struct {
	Scenario      string     `json:"scenario"`
	Specification string     `json:"specification"`
	Status        string     `json:"status"`
	Assertion     *Assertion `json:"assertion,omitempty"`
	Reason        string     `json:"reason,omitempty" said:"app"`
	FailedWith
}

type FaultRun struct {
	Fault         string     `json:"fault"`
	Driver        string     `json:"driver"`
	Expect        string     `json:"expect"`
	Scenario      string     `json:"scenario"`
	Specification string     `json:"specification"`
	Step          string     `json:"step"`
	Status        string     `json:"status"`
	Fired         *bool      `json:"fired,omitempty"`
	Verdict       string     `json:"verdict"`
	Assertion     *Assertion `json:"assertion,omitempty"`
	Invariant     string     `json:"invariant,omitempty"`
	Reason        string     `json:"reason,omitempty" said:"app"`
	FailedWith
	unjudged []string
}

func faultStep(sc *model.Scenario, f model.Fault) (string, error) {
	op, args := "fail", &f.Fail
	if f.Respond.Kind != 0 {
		op, args = "respond", &f.Respond
	}
	if args.Kind != yaml.MappingNode {
		return "", fmt.Errorf("fault %s: %s isn't a mapping", f.ID, op)
	}
	id, as, mark, savedID := faultStepID, faultHandle, faultMark, faultSavedID
	for n := 1; stepTaken(sc, id, as, mark, savedID); n++ {
		id, as, mark, savedID = fmt.Sprintf("%s-%d", faultStepID, n), fmt.Sprintf("%s_%d", faultHandle, n), fmt.Sprintf("%s_%d", faultMark, n), fmt.Sprintf("%s_%d", faultSavedID, n)
	}
	str := func(v string) *yaml.Node { return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: v} }
	mapping := func(kv ...*yaml.Node) *yaml.Node { return &yaml.Node{Kind: yaml.MappingNode, Content: kv} }
	active := mapping(str("equal"), mapping(str("$.active"), &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!bool", Value: "true"}))
	step, err := flow(mapping(str("id"), str(id), str("do"), str(f.Driver+"."+op), str("as"), str(as), str("with"), copyNode(args), str("expect"), active,
		str("save"), mapping(str(mark), str(lastSeq), str(savedID), str(controlID))))
	if err != nil {
		return "", fmt.Errorf("fault %s: its step: %w", f.ID, err)
	}
	return step, nil
}

func stepTaken(sc *model.Scenario, id, as, mark, savedID string) bool {
	for _, list := range [][]model.Step{sc.Setup, sc.Steps, sc.Cleanup, sc.Teardown} {
		for _, st := range list {
			_, marks := st.Save[mark]
			_, names := st.Save[savedID]
			if marks || names || st.ID == id || st.ID == id+firedSuffix || st.As == as {
				return true
			}
		}
	}
	return false
}

func firedStep(fault model.Step) (model.Step, error) {
	driver, _, ok := strings.Cut(fault.Do, ".")
	mark, savedID := "", ""
	for name, from := range fault.Save {
		switch from.From {
		case lastSeq:
			mark = name
		case controlID:
			savedID = name
		}
	}
	if !ok || mark == "" || savedID == "" {
		return model.Step{}, fmt.Errorf("the fault's step doesn't save both its mark from %s and its id from %s, so whether the fault fired can't be read", lastSeq, controlID)
	}
	text := fmt.Sprintf("{id: %q, do: %q, with: {after: %q, where: {$.fault_id: %q}}, expect: {present: [$.count]}, eventually: {within: 1s}}", fault.ID+firedSuffix, driver+".received", "${"+mark+"}", "${"+savedID+"}")
	var st model.Step
	if err := yaml.Unmarshal([]byte(text), &st); err != nil {
		return model.Step{}, fmt.Errorf("the step that reads whether the fault fired doesn't parse: %v", err)
	}
	return st, nil
}

func (e *engine) runFaults() {
	faults := e.p.Campaign.Faults
	if faults == nil {
		return
	}
	outcome := &FaultsOutcome{Runs: []FaultRun{}}
	e.out.Faults = outcome
	defer func() { outcome.Controls = append([]FaultControl{}, e.controls...) }()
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
					fr.Step = step
					e.runWithFault(ref, &fr)
				}
			}
			fr.Verdict, fr.Reason = faultVerdict(fr)
			outcome.add(fr)
			e.note("fault %s on %s: %s, %s", f.ID, id, fr.Status, fr.Verdict)
		}
	}
}

func (e *engine) runWithFault(ref scenarioRef, fr *FaultRun) {
	switch c := e.control(ref); c.Status {
	case rowPassed:
	case rowNotRun:
		fr.Status, fr.Reason = rowNotRun, controlNotRun+c.Reason
		return
	default:
		fr.Status, fr.Reason = rowNotRun, controlFailed+c.why()
		return
	}
	res, fired := e.runFault(ref, fr.Step)
	fr.Status, fr.Reason, fr.Fired = res.status, res.reason, fired
	if res.status == rowFailed {
		fr.show(res.fails, res.skipped)
		fr.unjudged = res.unjudged
	}
}

func (fr *FaultRun) show(fails []Failure, skipped []string) {
	shown := fails[0]
	if fr.Expect == model.FaultExpectFail || fr.Fired == nil || !*fr.Fired {
		if i := slices.IndexFunc(fails, func(f Failure) bool { return f.Invariant != "" && f.ownFailure() }); i >= 0 {
			shown = fails[i]
		}
	}
	fr.Assertion, fr.Invariant, fr.FailedWith = &shown.Assertion, shown.Invariant, besides(fails, shown, skipped)
}

func (e *engine) reproduces(fr, captured FaultRun) (*Assertion, bool) {
	if captured.Assertion == nil || fr.Assertion == nil {
		return fr.Assertion, captured.Assertion == nil && fr.Assertion == nil
	}
	fails := append([]Failure{{Invariant: fr.Invariant, Assertion: *fr.Assertion}}, fr.Others...)
	saved := e.saved(Failure{Invariant: captured.Invariant, Assertion: *captured.Assertion}, captured.Others)
	e.shapes.learn(assertionsOf(saved), assertionsOf(fails))
	same, ok := amongFailures(fails, saved[0])
	if !ok {
		return fr.Assertion, false
	}
	return &same.Assertion, true
}

func (e *engine) control(ref scenarioRef) FaultControl {
	for _, c := range e.controls {
		if c.Scenario == ref.sc.ID {
			return c
		}
	}
	c := FaultControl{Scenario: ref.sc.ID, Specification: ref.path}
	r := e.runScenario(e.wall, ref, *ref.sc, false)
	switch r.status {
	case runHeld:
		c.Status = rowPassed
	case runFailed:
		c.Status, c.Assertion, c.FailedWith = rowFailed, &r.fails[0].Assertion, besides(r.fails, r.fails[0], r.skipped)
	case runCaught:
		c.Status, c.Reason = rowDiscarded, leftReason(r.fails, r.skipped)
	default:
		c.Status, c.Reason = r.status, r.reason
	}
	e.controls = append(e.controls, c)
	e.note("fault control %s without a fault: %s", c.Scenario, c.Status)
	return c
}

func (c FaultControl) why() string {
	if a := c.Assertion; a != nil {
		return failedLine(*a) + othersText(c.Others)
	}
	return c.Status + ": " + c.Reason
}

func faultVerdict(fr FaultRun) (string, string) {
	ran := fr.Status == rowPassed || fr.Status == rowFailed
	switch {
	case ran && fr.Invariant != "":
		return VerdictCounterexample, "the scenario left state behind with the fault: the environment invariant " + fr.Invariant + " didn't hold after it"
	case ran && fr.Fired == nil:
		return VerdictInconclusive, fr.Reason
	case ran && !*fr.Fired:
		return VerdictUnexercised, neverFired
	case fr.Status == rowPassed && fr.Expect == model.FaultExpectFail:
		return VerdictCounterexample, "the scenario passed with the fault, so nothing it checks noticed the fault"
	case fr.Status == rowFailed && fr.Expect == model.FaultExpectPass:
		return VerdictCounterexample, "the scenario failed with the fault, which it must pass with"
	case ran:
		return VerdictAsExpected, ""
	}
	return VerdictInconclusive, fr.Reason
}

func (outcome *FaultsOutcome) add(fr FaultRun) {
	switch fr.Status {
	case rowPassed, rowFailed:
		outcome.Ran++
	case rowNotRun:
		outcome.NotRun++
	default:
		outcome.Discarded++
	}
	switch fr.Verdict {
	case VerdictAsExpected:
		outcome.AsExpected++
	case VerdictCounterexample:
		outcome.Counterexamples++
	case VerdictUnexercised:
		outcome.Unexercised++
	}
	outcome.Runs = append(outcome.Runs, fr)
}

func (e *engine) runFault(ref scenarioRef, stepText string) (rowResult, *bool) {
	if why := e.haltReason(e.wall); why != "" {
		return rowResult{status: rowNotRun, reason: why}, nil
	}
	var step model.Step
	if err := yaml.Unmarshal([]byte(stepText), &step); err != nil {
		return rowResult{status: rowDiscarded, reason: "the fault's step doesn't parse: " + err.Error()}, nil
	}
	fired, err := firedStep(step)
	if err != nil {
		return rowResult{status: rowDiscarded, reason: err.Error()}, nil
	}
	sc := *ref.sc
	sc.Steps = append([]model.Step{step}, ref.sc.Steps...)
	sc.Cleanup = append([]model.Step{fired}, ref.sc.Cleanup...)
	spec := *ref.spec
	spec.Scenarios = []model.Scenario{sc}
	run, err := e.run(e.wall, e.base, []runner.SpecFile{{Path: ref.path, Spec: &spec}}, true, nil)
	if err != nil {
		if reason, ok := refusedByDrivers(err); ok {
			return rowResult{status: rowDiscarded, refused: true, reason: reason}, nil
		}
		return rowResult{status: rowNotRun, reason: e.cantRun("the scenarios with a fault couldn't run", err)}, nil
	}
	i := slices.IndexFunc(run.Scenarios, func(r runner.ScenarioResult) bool { return r.ID == sc.ID })
	if i < 0 {
		return rowResult{status: rowDiscarded, reason: "the run reported no result for it"}, nil
	}
	res := e.judge(run, run.Scenarios[i])
	if res.status != rowPassed && res.status != rowFailed {
		return res, nil
	}
	ok, why := faultFired(run.Scenarios[i], fired.ID)
	if why != "" {
		res.reason = "whether the fault fired couldn't be read: " + why
		return res, nil
	}
	return res, &ok
}

func faultFired(sc runner.ScenarioResult, id string) (bool, string) {
	i := slices.IndexFunc(sc.Steps, func(st runner.StepResult) bool { return st.Phase == runner.PhaseCleanup && st.ID == id })
	if i < 0 {
		return false, "the run reported no result for step " + id
	}
	st := sc.Steps[i]
	if st.Result != runner.Pass {
		return false, strings.TrimSpace(fmt.Sprintf("step %s didn't pass: %s %s %s", id, st.Result, st.Reason, st.Message))
	}
	fact, ok := st.Fact()
	m, isMap := fact.(map[string]any)
	if !ok || !isMap {
		return false, "step " + id + " kept no fact"
	}
	n, isNumber := expr.Number(m["count"])
	if !isNumber || !n.IsInt() || n.Sign() < 0 {
		return false, fmt.Sprintf("step %s gave no count of entries, but %v", id, m["count"])
	}
	return n.Sign() > 0, ""
}

func (outcome *FaultsOutcome) result() keyResult {
	if outcome == nil || outcome.Runs == nil {
		return keyResult{}
	}
	k := keyResult{found: outcome.Counterexamples}
	k.summary = fmt.Sprintf("ran %d of %s with a fault: %d as expected, %s, %d unexercised", outcome.Ran, plural.Count(len(outcome.Runs), "scenario"), outcome.AsExpected, plural.Count(outcome.Counterexamples, "counterexample"), outcome.Unexercised)
	for _, fr := range outcome.Runs {
		if fr.Verdict == VerdictInconclusive || fr.Verdict == VerdictUnexercised {
			k.inconclusive = append(k.inconclusive, fmt.Sprintf("fault %s on scenario %s: %s", fr.Fault, fr.Scenario, fr.Reason))
		}
	}
	if outcome.Ran == 0 {
		k.inconclusive = append(k.inconclusive, "faults: no scenario with a fault ran to a pass or a failure")
	}
	return k
}

func (e *engine) bindFault(fr FaultRun) (scenarioRef, FaultRun, string) {
	i := slices.IndexFunc(e.p.Campaign.Faults, func(f model.Fault) bool { return f.ID == fr.Fault })
	if i < 0 {
		return scenarioRef{}, FaultRun{}, "the campaign has no fault " + fr.Fault
	}
	f := e.p.Campaign.Faults[i]
	ref, ok := e.scenarios[fr.Scenario]
	switch {
	case !slices.Contains(f.Scenarios, fr.Scenario):
		return scenarioRef{}, FaultRun{}, "fault " + f.ID + " doesn't name scenario " + fr.Scenario + " in its scenarios"
	case fr.Expect != f.Expect:
		return scenarioRef{}, FaultRun{}, "the report says fault " + f.ID + " expects " + fr.Expect + ", but the campaign's fault expects " + f.Expect
	case !ok:
		return scenarioRef{}, FaultRun{}, "no listed specification has a scenario " + fr.Scenario
	case fr.Specification != ref.path:
		return scenarioRef{}, FaultRun{}, "the report's specification " + fr.Specification + " doesn't hold scenario " + fr.Scenario + "; " + ref.path + " does"
	}
	step, err := faultStep(ref.sc, f)
	if err != nil {
		return scenarioRef{}, FaultRun{}, err.Error()
	}
	if step != fr.Step {
		return scenarioRef{}, FaultRun{}, "fault " + f.ID + " now adds another step to scenario " + fr.Scenario + " than the one the report captured: " + step
	}
	if fr.Assertion != nil {
		why := ""
		if fr.Invariant != "" || fr.Assertion.OnLog() {
			why = e.capturedOutside(fr.Invariant, *fr.Assertion)
		} else {
			why = capturedIn(ref.sc.Steps, "scenario "+fr.Scenario, *fr.Assertion)
		}
		if why != "" {
			return scenarioRef{}, FaultRun{}, why
		}
	}
	return ref, FaultRun{Fault: f.ID, Driver: f.Driver, Expect: f.Expect, Scenario: fr.Scenario, Specification: ref.path, Step: step, Verdict: VerdictCounterexample, Assertion: fr.Assertion, Invariant: fr.Invariant}, ""
}

func (e *engine) replayFault(fr FaultRun) Replayed {
	rp := Replayed{Key: KeyFaults, Fault: fr.Fault, Scenario: fr.Scenario}
	ref, bound, why := e.bindFault(fr)
	if why != "" {
		rp.Runs = discardedRuns(why, InputFault)
		return rp
	}
	rp.Runs = []ReplayRun{e.replayFaultRun(ref, bound)}
	rp.found.fault = &bound
	return rp
}

func (e *engine) replayFaultRun(ref scenarioRef, fr FaultRun) ReplayRun {
	again := FaultRun{Expect: fr.Expect, Step: fr.Step}
	e.runWithFault(ref, &again)
	verdict, reason := faultVerdict(again)
	shown, same := e.reproduces(again, fr)
	other := ""
	if fr.Assertion != nil && again.Assertion != nil {
		other = cmp.Or(otherMessage(*fr.Assertion, append([]Assertion{*again.Assertion}, assertionsOf(again.Others)...)), notJudged(fr.Invariant, *fr.Assertion, again.unjudged))
	}
	out := ReplayRun{Input: InputFault, Assertion: shown}
	switch {
	case verdict == VerdictInconclusive || verdict == VerdictUnexercised:
		out.Status, out.Reason = ReplayDiscarded, reason
	case verdict == VerdictCounterexample && same:
		out.Status = Reproduces
	case verdict == VerdictCounterexample && other != "":
		out.Status, out.Reason = ReplayDiscarded, other
	case verdict == VerdictCounterexample:
		out.Status, out.Reason = DoesNotReproduce, "it is a counterexample for another reason: "+reason
	default:
		out.Status = DoesNotReproduce
	}
	return out
}

type promotedFault struct {
	Specification string    `yaml:"specification"`
	Scenario      string    `yaml:"scenario"`
	Fault         string    `yaml:"fault"`
	Expect        string    `yaml:"expect"`
	Step          yaml.Node `yaml:"step"`
}

func (e *engine) promoteFault(fr FaultRun) Promoted {
	pr := Promoted{Key: KeyFaults, Fault: fr.Fault, Scenario: fr.Scenario, Input: InputFault}
	file, err := e.promotePath(promotedFaultName(fr.Fault, fr.Scenario))
	if err == nil {
		pr.File = file
		err = writePromotedFault(fr, file)
	}
	if err != nil {
		pr.Rerun, pr.Reason = ReplayDiscarded, err.Error()
		return pr
	}
	res := e.rerunPromotedFault(fr, file)
	pr.Rerun, pr.Reason = res.Status, res.Reason
	return pr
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

func (e *engine) rerunPromotedFault(fr FaultRun, file string) ReplayRun {
	fail := func(reason string) ReplayRun {
		return ReplayRun{Input: inputPromoted, Status: ReplayDiscarded, Reason: reason}
	}
	data, err := os.ReadFile(file)
	if err != nil {
		return fail(err.Error())
	}
	var pf promotedFault
	if err := yaml.Unmarshal(data, &pf); err != nil {
		return fail("the promoted file doesn't parse: " + err.Error())
	}
	ref, ok := e.scenarios[fr.Scenario]
	if pf.Scenario != fr.Scenario || pf.Fault != fr.Fault || pf.Expect != fr.Expect || pf.Step.Kind != yaml.MappingNode || !ok {
		return fail("the promoted file doesn't hold fault " + fr.Fault + "'s step for scenario " + fr.Scenario)
	}
	step, err := flow(&pf.Step)
	if err != nil {
		return fail("the promoted file's step: " + err.Error())
	}
	again := fr
	again.Step = step
	run := e.replayFaultRun(ref, again)
	run.Input = inputPromoted
	return run
}
