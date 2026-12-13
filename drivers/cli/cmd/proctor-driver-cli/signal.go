package main

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/bezmoradi/proctor/protocol"
)

func (d *driver) signalProblem(name, to string) string {
	w := d.wrapper
	switch {
	case w == nil:
	case name == "STOP" || name == "CONT":
		return fmt.Sprintf("SIG%s can't go through the binding's wrapper %s: SIGSTOP would stop the wrapper, not the program, since no process can catch SIGSTOP to pass it on, and SIGCONT would continue only the wrapper; check stopping a command run without a wrapper or in the binding's container", name, w.path)
	case w.sandbox != nil && to != toProgram:
		return fmt.Sprintf("the binding's wrapper is proctor-sandbox, whose container's init passes a signal on to the program alone, never to what the program started in the container, so a signal can't reach the process group; give to: %s", toProgram)
	}
	return ""
}

func (v *validation) checkSignal(d *driver, raw any) {
	args, _ := raw.(map[string]any)
	name, _ := args["signal"].(string)
	to, hasTo := args["to"].(string)
	if !hasTo {
		to = toGroup
	}
	if why := d.signalProblem(name, to); why != "" {
		at := "$.with.signal"
		if name != "STOP" && name != "CONT" {
			at = "$.with.to"
		}
		v.add(processRule, at, "%s", why)
	}
}

func (d *driver) signal(proc *process, p protocol.CallParams, began time.Time) (protocol.CallResult, error) {
	var a signalArgs
	if err := protocol.Decode(p.Args, &a); err != nil || !slices.Contains(signalNames, a.Signal) {
		return protocol.CallResult{}, protocol.Lastingf(protocol.CauseInvalidRequest, "%s: with.signal must be one of %s (%s)", p.Op, strings.Join(signalNames, ", "), processRule)
	}
	if a.To == "" {
		a.To = toGroup
	}
	if !slices.Contains(signalTargets, a.To) {
		return protocol.CallResult{}, protocol.Lastingf(protocol.CauseInvalidRequest, "%s: with.to must be %s (%s)", p.Op, strings.Join(signalTargets, " or "), processRule)
	}
	if why := d.signalProblem(a.Signal, a.To); why != "" {
		return protocol.CallResult{}, protocol.Lastingf(protocol.CauseInvalidRequest, "%s: %s (%s)", p.Op, why, processRule)
	}
	whole := a.To == toGroup
	target := fmt.Sprintf("the process group of command %s (pid %d%s)", proc.c.Name, proc.pid, proc.where)
	if !whole {
		target = fmt.Sprintf("the program of command %s (pid %d%s)", proc.c.Name, proc.pid, proc.where)
	}
	running := !proc.exited()
	state := "which was still running"
	switch {
	case running:
	case whole:
		state = "whose program had already exited, so only what it left in the group got it"
	default:
		return protocol.CallResult{
			Fact:     map[string]any{"command": proc.c.Name, "signal": a.Signal, "running": false},
			Evidence: protocol.Evidence{Summary: fmt.Sprintf("didn't send SIG%s to %s, which had already exited", a.Signal, target), DurationMS: time.Since(began).Milliseconds()},
		}, nil
	}
	if err := proc.send(a.Signal, whole); err != nil {
		return protocol.CallResult{}, protocol.Errorf(protocol.CauseQueryError, "sending SIG%s to %s failed: %v", a.Signal, target, err)
	}
	return protocol.CallResult{
		Fact:     map[string]any{"command": proc.c.Name, "signal": a.Signal, "running": running},
		Evidence: protocol.Evidence{Summary: fmt.Sprintf("sent SIG%s to %s, %s", a.Signal, target, state), DurationMS: time.Since(began).Milliseconds()},
	}, nil
}
