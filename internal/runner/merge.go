package runner

import (
	"fmt"
	"slices"
	"sort"
	"strings"

	"github.com/bezmoradi/proctor/protocol/plural"
	"proctor/internal/model"
)

const (
	ReasonInstanceNotStarted = "instance_not_started"
	CoverageRule             = "ENV-05"
)

type Part struct {
	Instance    model.Instance
	Outcome     *Outcome
	Target      string
	Code        int
	Problem     string
	Stopped     string
	StopMessage string
}

var exitRank = map[int]int{0: 0, ExitError: 1, 1: 2, ExitInvalid: 3, ExitIntegrity: 4}

var identityRank = map[Result]int{Pass: 0, NotRun: 1, Error: 2, Fail: 3}

func WorseExit(a, b int) int {
	if exitRank[b] > exitRank[a] {
		return b
	}
	return a
}

func InstanceNotStarted(specs []SpecFile, in model.Instance) *Outcome {
	out := NotStarted(specs, ReasonInstanceNotStarted, nil)
	for i := range out.Scenarios {
		out.Scenarios[i].Message = NotStartedMessage(in)
	}
	return out
}

func Interrupted(specs []SpecFile) *Outcome {
	out := NotStarted(specs, ReasonAborted, nil)
	out.Aborted = true
	return out
}

const PrepareFailedMessage = "no instance started, because the prepare script failed; why is given once, on the prepare line above (instances.prepare_problem in JSON)"

func PrepareFailed(specs []SpecFile) *Outcome {
	out := NotStarted(specs, ReasonInstanceNotStarted, nil)
	for i := range out.Scenarios {
		out.Scenarios[i].Message = PrepareFailedMessage
	}
	return out
}

func NotStartedMessage(in model.Instance) string {
	return fmt.Sprintf("instance %d (%s) didn't start; the reason is given once, on the instance's line above (instances.runs[].problem in JSON)", in.Index, in.Name)
}

type Judging struct {
	RunID  string
	Queue  *Queue
	Want   []SpecFile
	Placed map[string]bool
	Rounds int
	Order  map[string]int
	Scrub  *SharedScrub
}

func (j Judging) Merge(runners []*Runner, parts []Part) *Outcome {
	return j.judge(runners, parts, merge)
}

func (j Judging) Combine(runners []*Runner, parts []Part) *Outcome {
	return j.judge(runners, parts, combine)
}

func (j Judging) judge(runners []*Runner, parts []Part, join func(Judging, []Part) *Outcome) *Outcome {
	for k, rn := range runners {
		if rn != nil {
			rn.scanLogAgain(parts[k].Outcome)
		}
	}
	for k, rn := range runners {
		if rn != nil {
			rn.settle(parts[k].Outcome)
		}
	}
	addLeftOver(j.Queue, parts)
	out := join(j, parts)
	if out.Summary.NotRun == 0 {
		out.Unseen = unseenBy(runners, j.Want)
	}
	(&Runner{scrub: j.Scrub.s}).scrubOutcome(out)
	out.Summary.IntegrityViolations = append([]string{}, out.Violations...)
	return out
}

func (o *Outcome) NeverReady() bool {
	return o.Readiness != TargetReady && len(o.Violations) == 0
}

func addLeftOver(queue *Queue, parts []Part) {
	rest := queue.Rest()
	if len(rest) == 0 {
		return
	}
	for _, p := range parts {
		if p.Stopped == "" || p.Outcome == nil {
			continue
		}
		msg := p.StopMessage
		if msg == "" && p.Stopped != ReasonAborted {
			msg = fmt.Sprintf("instance %d (%s) stopped (%s) before it took the scenario's file from the queue, and no other instance took it", p.Instance.Index, p.Instance.Name, p.Stopped)
		}
		AddNotRun(p.Outcome, rest, p.Stopped, msg)
		return
	}
	for _, p := range parts {
		if p.Outcome != nil && p.Code != 0 {
			AddNotRun(p.Outcome, rest, ReasonInstanceNotStarted, "no instance started, so no instance took the scenario's file; why each didn't is given once, on its instance's line above (instances.runs[].problem in JSON)")
			return
		}
	}
}

func AddNotRun(o *Outcome, specs []SpecFile, reason, message string) {
	for _, f := range specs {
		if f.Spec == nil {
			continue
		}
		for _, sc := range f.Spec.Scenarios {
			res := notRunScenario(f.Path, sc, reason)
			res.Message = message
			o.add(f, sc, res)
		}
	}
}

func merge(j Judging, parts []Part) *Outcome {
	out := &Outcome{RunID: j.RunID, Scenarios: []ScenarioResult{}}
	var targets []string
	setupCode := 0
	ready, checked := true, false
	for _, p := range parts {
		o := p.Outcome
		tag := fmt.Sprintf("instance %d (%s): ", p.Instance.Index, p.Instance.Name)
		if p.Code != 0 {
			setupCode = WorseExit(setupCode, p.Code)
			if p.Code == ExitIntegrity {
				out.Violations = append(out.Violations, tag+p.Problem)
			}
		}
		if o == nil {
			continue
		}
		out.Aborted = out.Aborted || o.Aborted
		if o.Target != "" && !slices.Contains(targets, o.Target) {
			targets = append(targets, o.Target)
		}
		checked = checked || o.Readiness != ""
		if o.Readiness != "" && o.Readiness != TargetReady && ready {
			out.Readiness, ready = tag+o.Readiness, false
		}
		for _, v := range o.Violations {
			out.Violations = append(out.Violations, tag+v)
		}
		if o.Identity != nil && (out.Identity == nil || identityRank[o.Identity.Result] > identityRank[out.Identity.Result]) {
			out.Identity = o.Identity
		}
		for _, d := range o.Drivers {
			d.Instance = p.Instance.Index
			out.Drivers = append(out.Drivers, d)
		}
		own := tag
		if len(parts) == 1 {
			own = ""
		}
		out.LogSecrets = out.LogSecrets.merge(o.LogSecrets, own)
		for _, st := range o.DirtyStart {
			st.Message = tag + st.Message
			out.DirtyStart = append(out.DirtyStart, st)
		}
		for _, fr := range o.Fixtures {
			fr.Instance = p.Instance.Index
			out.Fixtures = append(out.Fixtures, fr)
		}
		for _, sc := range o.Scenarios {
			sc.Instance = p.Instance.Index
			out.Scenarios = append(out.Scenarios, sc)
		}
		for _, t := range o.Tables {
			t.Instance = p.Instance.Index
			out.Tables = append(out.Tables, t)
		}
	}
	if ready && checked {
		out.Readiness = TargetReady
	}
	if len(targets) == 0 {
		for _, p := range parts {
			if p.Target != "" && !slices.Contains(targets, p.Target) {
				targets = append(targets, p.Target)
			}
		}
	}
	out.Target = strings.Join(targets, ", ")
	out.sortResults(j.Want, j.Placed, j.Order)
	out.checkCoverage(j.Want, j.Placed, parts, max(j.Rounds, 1))
	out.summarizeOnce()
	s := &out.Summary
	switch {
	case len(out.Violations) > 0:
		out.ExitCode = ExitIntegrity
	case out.Identity != nil && out.Identity.Result == Fail:
		out.ExitCode = ExitInvalid
	case s.Failed > 0 || out.LogSecrets.failed():
		out.ExitCode = 1
	case s.Errors > 0 || s.NotRun > 0 || s.Scenarios == 0 || out.Aborted || out.LogSecrets.errored():
		out.ExitCode = ExitError
	}
	out.ExitCode = WorseExit(out.ExitCode, setupCode)
	out.Result = resultNames[out.ExitCode]
	return out
}

var resultNames = map[int]string{0: "passed", 1: "failed", ExitError: "error", ExitInvalid: "invalid", ExitIntegrity: "integrity_violation"}

func combine(j Judging, parts []Part) *Outcome {
	if len(parts) != 1 || parts[0].Outcome == nil {
		return merge(j, parts)
	}
	p := parts[0]
	out := p.Outcome
	out.sortResults(j.Want, nil, j.Order)
	out.checkCoverage(j.Want, nil, parts, 1)
	out.Summary = Summary{}
	out.finish()
	out.ExitCode = WorseExit(out.ExitCode, p.Code)
	out.Result = resultNames[out.ExitCode]
	return out
}

func (o *Outcome) sortResults(want []SpecFile, placed map[string]bool, order map[string]int) {
	pos := map[string]int{}
	for _, f := range want {
		if f.Spec == nil {
			continue
		}
		for i, sc := range f.Spec.Scenarios {
			table := ""
			if sc.Case != nil {
				table = sc.Case.Key
			}
			pos[resultKey(f.Path, table, sc.ID)] = i
		}
	}
	before := func(specA, specB, keyA, keyB string, roundA, roundB, inA, inB int) bool {
		switch {
		case order[specA] != order[specB]:
			return order[specA] < order[specB]
		case roundA != roundB:
			return roundA < roundB
		case placed[specA] && inA != inB:
			return inA < inB
		}
		return pos[keyA] < pos[keyB]
	}
	sort.SliceStable(o.Scenarios, func(i, j int) bool {
		a, b := o.Scenarios[i], o.Scenarios[j]
		return before(a.Spec, b.Spec, resultKey(a.Spec, a.tableKey, a.ID), resultKey(b.Spec, b.tableKey, b.ID), a.Round, b.Round, a.Instance, b.Instance)
	})
	firstRow := func(t TableResult) string {
		if len(t.Rows) == 0 {
			return ""
		}
		return resultKey(t.Spec, t.key, t.Rows[0].Case)
	}
	sort.SliceStable(o.Tables, func(i, j int) bool {
		a, b := o.Tables[i], o.Tables[j]
		return before(a.Spec, b.Spec, firstRow(a), firstRow(b), a.Round, b.Round, a.Instance, b.Instance)
	})
}

func (o *Outcome) checkCoverage(want []SpecFile, placed map[string]bool, parts []Part, rounds int) {
	ran := 0
	for _, p := range parts {
		if p.Outcome != nil {
			ran++
		}
	}
	have := map[string]int{}
	for _, sc := range o.Scenarios {
		have[resultKey(sc.Spec, sc.tableKey, sc.ID)]++
	}
	var missing, twice []string
	for _, f := range want {
		if f.Spec == nil {
			continue
		}
		expect := rounds
		if placed[f.Path] {
			expect = ran * rounds
		}
		for _, sc := range f.Spec.Scenarios {
			table, name := "", sc.ID
			if sc.Case != nil {
				table, name = sc.Case.Key, sc.Case.Label()+"/"+sc.ID
			}
			k := resultKey(f.Path, table, sc.ID)
			switch n := have[k]; {
			case n < expect:
				missing = append(missing, f.Path+": "+name)
				if n == 0 {
					o.add(f, sc, notRunScenario(f.Path, sc, ReasonNotStarted))
				}
			case n > expect:
				twice = append(twice, f.Path+": "+name)
			}
			delete(have, k)
		}
	}
	for k := range have {
		parts := strings.SplitN(k, "\x00", 3)
		twice = append(twice, parts[0]+": "+parts[2]+" (not selected)")
	}
	sort.Strings(twice)
	if len(missing) > 0 {
		o.Violations = append(o.Violations, fmt.Sprintf("%s: the instances left out %s, so the run checked less than one run would: %s; this is a bug in Proctor, so report it with the run's report", CoverageRule, plural.Count(len(missing), "selected scenario"), strings.Join(missing, ", ")))
	}
	if len(twice) > 0 {
		o.Violations = append(o.Violations, fmt.Sprintf("%s: the instances ran %s more often than the selection asks: %s; this is a bug in Proctor, so report it with the run's report", CoverageRule, plural.Count(len(twice), "scenario"), strings.Join(twice, ", ")))
	}
}

func (o *Outcome) summarizeOnce() {
	s := &o.Summary
	s.FailedIDs, s.ErroredIDs, s.IntegrityViolations = []string{}, []string{}, []string{}
	type once struct {
		id    string
		table bool
		res   Result
	}
	var keys []string
	seen := map[string]*once{}
	for _, sc := range o.Scenarios {
		for _, st := range sc.Steps {
			s.Assertions += len(st.Assertions)
			s.Steps.add(st.Result)
		}
		k := resultKey(sc.Spec, sc.tableKey, sc.ID)
		id := sc.ID
		if sc.Table != "" {
			id = sc.Table + "/" + sc.ID
		}
		e := seen[k]
		if e == nil {
			e = &once{id: id, table: sc.Table != "", res: sc.Result}
			seen[k] = e
			keys = append(keys, k)
			continue
		}
		if CountsBefore(sc.Result, e.res) {
			e.res = sc.Result
		}
	}
	for _, k := range keys {
		e := seen[k]
		s.Scenarios++
		switch e.res {
		case Pass:
			s.Passed++
		case Fail:
			s.Failed++
			s.FailedIDs = append(s.FailedIDs, e.id)
		case Error:
			s.Errors++
			s.ErroredIDs = append(s.ErroredIDs, e.id)
		default:
			s.NotRun++
		}
		if e.table {
			s.TableCases.add(e.res)
		} else {
			s.PlainScenarios.add(e.res)
		}
	}
	s.PassesWithHelp = passesWithHelp(o.Scenarios, func(sc ScenarioResult) bool {
		return seen[resultKey(sc.Spec, sc.tableKey, sc.ID)].res == Pass
	})
}

func CountsBefore(a, b Result) bool { return onceRank[a] > onceRank[b] }

func (o *Outcome) DownFailed() {
	if o.ExitCode == 0 && o.Summary.Passed == o.Summary.Scenarios {
		o.Reason = ReasonDownFailed
	}
	o.ExitCode = WorseExit(o.ExitCode, ExitError)
	o.Result = resultNames[o.ExitCode]
}

var onceRank = map[Result]int{Pass: 0, NotRun: 1, Error: 2, Fail: 3}
