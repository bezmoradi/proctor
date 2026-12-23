package discover

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/bezmoradi/proctor/protocol/plural"
	"proctor/internal/model"
)

func prefix(sc *model.Scenario, k int) model.Scenario {
	p := *sc
	p.Steps = slices.Clone(sc.Steps[:k])
	return p
}

func (e *engine) checkpoints(ctx context.Context) {
	for _, id := range e.p.Campaign.Checkpoints {
		ref, ok := e.scenarios[id]
		cp := Checkpoint{Scenario: id, Checked: []int{}}
		switch {
		case !ok:
			cp.Status, cp.Reason = CheckpointNotRun, "no listed specification has a scenario "+id
		case len(e.base.Config.Invariants) == 0:
			cp.Specification, cp.Steps = ref.path, len(ref.sc.Steps)
			cp.Status, cp.Reason = CheckpointNotRun, "proctor.yaml declares no environment invariants, so there is nothing to check after each step"
		default:
			cp.Specification, cp.Steps = ref.path, len(ref.sc.Steps)
			e.checkpoint(ctx, ref, &cp)
		}
		slices.Sort(cp.Checked)
		e.note("checkpoints %s: %s, %d of %d steps checked", id, cp.Status, len(cp.Checked), cp.Steps)
		e.out.Checkpoints = append(e.out.Checkpoints, cp)
	}
}

func (e *engine) checkpoint(ctx context.Context, ref scenarioRef, cp *Checkpoint) {
	n := cp.Steps
	full := e.runScenario(ctx, ref, *ref.sc, false)
	switch full.status {
	case runHeld:
		cp.Checked = append(cp.Checked, n)
	case runNotRun:
		cp.Status, cp.Reason = CheckpointNotRun, full.reason
		return
	case runCaught:
		cp.Status, cp.Reason = CheckpointInconclusive, "its full run leaves state behind ("+full.leftText()+"), which proctor run reports; a checkpoint looks for state that is wrong only partway through"
		return
	case runFailed:
		cp.Status, cp.Reason = CheckpointInconclusive, "its full run failed at "+full.fails[0].Where()+": "+full.messageAndRest()
		return
	default:
		cp.Status, cp.Reason = CheckpointInconclusive, "its full run didn't pass: "+full.reason
		return
	}
	for k := 1; k < n; k++ {
		r := e.runScenario(ctx, ref, prefix(ref.sc, k), true)
		switch r.status {
		case runHeld:
			cp.Checked = append(cp.Checked, k)
			continue
		case runCaught:
			cp.Checked = append(cp.Checked, k)
			var logs []Failure
			for _, fl := range r.fails {
				if fl.OnLog() {
					logs = append(logs, fl)
					continue
				}
				cp.Catches = append(cp.Catches, CheckpointCatch{Step: k, StepID: ref.sc.Steps[k-1].ID, Invariant: fl.Invariant, Assertion: fl.Assertion})
			}
			cp.Status = CheckpointCaught
			if k+1 < n {
				cp.Reason = prefixesNotRun(k+1, n-1) + ": the catch left state behind that every later run meets"
			}
			if len(logs) > 0 {
				cp.Reason = strings.TrimPrefix(cp.Reason+"; its log failed too: "+messages(logs), "; ")
			}
			return
		case runFailed:
			cp.Discards = append(cp.Discards, PrefixDiscard{Step: k, Reason: r.fails[0].Where() + " failed, though it passed in the full run: " + r.messageAndRest()})
		case runNotRun:
			cp.Status, cp.Reason = CheckpointInconclusive, prefixesNotRun(k, n-1)+": "+r.reason
			return
		default:
			if r.onLog {
				cp.Checked = append(cp.Checked, k)
			}
			cp.Discards = append(cp.Discards, PrefixDiscard{Step: k, Reason: r.reason})
		}
		if e.dirty != "" {
			cp.Status = CheckpointInconclusive
			if k+1 < n {
				cp.Reason = prefixesNotRun(k+1, n-1) + ": " + e.dirty
			}
			return
		}
	}
	cp.Status = CheckpointHeld
	if len(cp.Discards) > 0 {
		cp.Status = CheckpointInconclusive
	}
}

func prefixesNotRun(from, to int) string {
	if from == to {
		return fmt.Sprintf("prefix %d wasn't run", from)
	}
	return fmt.Sprintf("prefixes %d to %d weren't run", from, to)
}

func (o *Outcome) checkpointsResult(c *model.Discovery) keyResult {
	if len(c.Checkpoints) == 0 {
		return keyResult{}
	}
	var k keyResult
	checked := 0
	for _, cp := range o.Checkpoints {
		checked += len(cp.Checked)
		switch {
		case cp.Status == CheckpointCaught:
			k.found++
		case cp.Status == CheckpointNotRun:
			k.inconclusive = append(k.inconclusive, "checkpoint "+cp.Scenario+": not run: "+cp.Reason)
		case cp.Status == CheckpointInconclusive && cp.Reason != "":
			k.inconclusive = append(k.inconclusive, "checkpoint "+cp.Scenario+": "+cp.Reason)
		case cp.Status == CheckpointInconclusive:
			var unchecked, onLog []string
			for _, d := range cp.Discards {
				if slices.Contains(cp.Checked, d.Step) {
					onLog = append(onLog, strconv.Itoa(d.Step))
				} else {
					unchecked = append(unchecked, strconv.Itoa(d.Step))
				}
			}
			if len(unchecked) > 0 {
				k.inconclusive = append(k.inconclusive, fmt.Sprintf("checkpoint %s: the %s %s discarded, so the invariants weren't checked after %s", cp.Scenario, stepPrefixes(unchecked), plural.Word(len(unchecked), "was", "were"), thoseSteps(len(unchecked))))
			}
			if len(onLog) > 0 {
				k.inconclusive = append(k.inconclusive, fmt.Sprintf("checkpoint %s: the %s %s discarded for the application's log alone; the invariants held after %s", cp.Scenario, stepPrefixes(onLog), plural.Word(len(onLog), "was", "were"), thoseSteps(len(onLog))))
			}
		}
	}
	k.summary = fmt.Sprintf("checkpoints caught %d of %s, with the invariants checked after %s", k.found, plural.Count(len(c.Checkpoints), "scenario"), plural.Count(checked, "step"))
	return k
}

func stepPrefixes(steps []string) string {
	if len(steps) == 1 {
		return "prefix of step " + steps[0]
	}
	return "prefixes of steps " + strings.Join(steps, ", ")
}

func thoseSteps(n int) string {
	if n == 1 {
		return "that step"
	}
	return "those steps"
}
