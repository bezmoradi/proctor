package integrity

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"proctor/internal/model"
)

const (
	overlapRule        = "FAKE-03"
	simControlPath     = "/__proctor"
	everyTarget        = "*"
	defaultControlLife = 10 * time.Minute
)

var controlOps = []string{"fail", "respond", "script", "login"}

var programDrivers = []string{"cli", "compose"}

type placedStep struct {
	label string
	step  *model.Step
}

type fakeControl struct {
	placedStep
	driver, op   string
	kind, target string
	mayRunOut    bool
	left         time.Duration
}

type controlOverlap struct {
	earlier, later fakeControl
}

func (a fakeControl) overlaps(b fakeControl) bool {
	return a.driver == b.driver && a.kind == b.kind && (a.target == b.target || a.target == everyTarget || b.target == everyTarget)
}

func (a fakeControl) on() string {
	if a.target == everyTarget {
		return "every " + a.kind
	}
	return a.kind + " " + a.target
}

func (o controlOverlap) fix() string {
	if o.earlier.op == "script" {
		return "set both in one step, or give each a scenario of its own"
	}
	return "set both in one step, let the earlier one be used up first (times, or answers without then: keep), or give each a scenario of its own"
}

func controlOf(c *model.Config, at placedStep) (fakeControl, bool) {
	driver, op, _ := model.SplitDo(at.step.Do)
	args, _ := at.step.With.(map[string]any)
	if c.Drivers[driver].Official != model.OfficialFake || !slices.Contains(controlOps, op) {
		return fakeControl{}, false
	}
	fc := fakeControl{placedStep: at, driver: driver, op: op, left: defaultControlLife}
	name := func(kind string, v any) {
		if s, ok := v.(string); ok && s != "" && !strings.Contains(s, "${") {
			fc.kind, fc.target = kind, s
		}
	}
	for _, kind := range []string{"route", "method", "server", "client"} {
		name(kind, args[kind])
	}
	if smtp, ok := args["smtp"].(map[string]any); ok {
		name("SMTP stage", smtp["stage"])
	}
	if imap, ok := args["imap"].(map[string]any); ok {
		name("IMAP command", imap["command"])
		fc.target = strings.ToUpper(fc.target)
	}
	if fc.target == "" {
		return fakeControl{}, false
	}
	_, counted := args["times"]
	_, answers := args["answers"]
	fc.mayRunOut = counted || answers && args["then"] != "keep"
	if text, set := args["for"].(string); set {
		d, err := model.ParseDuration(text)
		fc.mayRunOut = fc.mayRunOut || err != nil || d < defaultControlLife
		fc.left = d
	}
	return fc, true
}

func mayEndControls(c *model.Config, st *model.Step) bool {
	driver, _, _ := model.SplitDo(st.Do)
	official := c.Drivers[driver].Official
	if official == "" || slices.Contains(programDrivers, official) {
		return true
	}
	return slices.ContainsFunc(stringLeaves(st.With), func(s string) bool { return strings.Contains(s, simControlPath) })
}

func longestWait(st *model.Step) time.Duration {
	var total time.Duration
	for _, text := range st.Durations() {
		if d, err := model.ParseDuration(text); err == nil {
			total += d
		}
	}
	if st.Repeat != nil {
		total *= time.Duration(max(st.Repeat.Times, 1))
	}
	return total
}

func controlOverlaps(c *model.Config, steps []placedStep) []controlOverlap {
	var out []controlOverlap
	var active []fakeControl
	for _, at := range steps {
		control, sets := controlOf(c, at)
		straightOn := sets && at.step.Wait == ""
		took := longestWait(at.step)
		active = slices.DeleteFunc(active, func(a fakeControl) bool {
			return a.mayRunOut && !straightOn || a.left <= took || mayEndControls(c, at.step)
		})
		for i := range active {
			active[i].left -= took
		}
		if !sets {
			continue
		}
		if i := slices.IndexFunc(active, control.overlaps); i >= 0 {
			out = append(out, controlOverlap{earlier: active[i], later: control})
			continue
		}
		active = append(active, control)
	}
	return out
}

func (r *Report) checkControlOverlaps(p string, sc *model.Scenario, c *model.Config) {
	var steps []placedStep
	for _, at := range stepsOf(p, sc) {
		if !at.cleanup {
			steps = append(steps, placedStep{label: fmt.Sprintf("%s (%s)", at.label, at.step.ID), step: at.step})
		}
	}
	for _, o := range controlOverlaps(c, steps) {
		r.add(Invalid, overlapRule, p, "%s: this %s on %s overlaps the %s on %s that step %s set, which is still active then, so the run would always stop here with an ERROR; %s",
			o.later.label, o.later.op, o.later.on(), o.earlier.op, o.earlier.on(), o.earlier.step.ID, o.fix())
	}
}

func (f *discoveryFile) checkFaultOverlap(where, op string, ft model.Fault, args any, sc *model.Scenario) {
	added := &model.Step{ID: ft.ID, Do: ft.Driver + "." + op, With: args}
	steps := make([]placedStep, 0, len(sc.Setup)+1+len(sc.Steps))
	for i := range sc.Setup {
		steps = append(steps, placedStep{step: &sc.Setup[i]})
	}
	steps = append(steps, placedStep{step: added})
	for i := range sc.Steps {
		steps = append(steps, placedStep{step: &sc.Steps[i]})
	}
	for _, o := range controlOverlaps(f.c, steps) {
		mine, other := o.earlier, o.later
		if other.step == added {
			mine, other = other, mine
		}
		if mine.step != added {
			continue
		}
		f.add(dscFaults, "%s: its %s on %s overlaps the %s on %s that step %s of scenario %s sets, and a fake takes one at a time (%s), so the run with the fault could never be judged; give the fault another %s, or list a scenario that doesn't set it",
			where, op, mine.on(), other.op, other.on(), other.step.ID, sc.ID, overlapRule, other.kind)
	}
}
