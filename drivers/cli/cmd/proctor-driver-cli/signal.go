package main

import (
	"context"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/bezmoradi/proctor/protocol"
	"github.com/bezmoradi/proctor/protocol/refs"
)

const maxWhenPattern = 1 << 10

type signalArgs struct {
	Signal string    `json:"signal"`
	To     string    `json:"to"`
	When   *whenArgs `json:"when"`
}

type whenArgs struct {
	Output string `json:"output"`
}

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

func whenPattern(pattern string) (*regexp.Regexp, string) {
	switch {
	case len(pattern) > maxWhenPattern:
		return nil, fmt.Sprintf("when.output holds %d bytes; at most %d are allowed", len(pattern), maxWhenPattern)
	case refs.Has(pattern):
		return nil, "when.output can't hold ${...}: the pattern is written as it is, so what the program writes is matched against fixed text"
	}
	re, err := regexp.Compile(pattern)
	switch {
	case err != nil:
		return nil, fmt.Sprintf("when.output isn't a pattern the driver can read (RE2 syntax): %v", err)
	case re.MatchString(""):
		return nil, fmt.Sprintf("when.output %q matches an empty text, so it would match before the program wrote anything; give a pattern that needs what the program writes, such as listening on", pattern)
	}
	return re, ""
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
	when, _ := args["when"].(map[string]any)
	if pattern, isText := when["output"].(string); isText {
		if _, why := whenPattern(pattern); why != "" {
			v.add(processRule, "$.with.when.output", "%s", why)
		}
	}
}

func (d *driver) signal(ctx context.Context, proc *process, p protocol.CallParams, began time.Time) (protocol.CallResult, error) {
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
	var re *regexp.Regexp
	if a.When != nil {
		var why string
		if re, why = whenPattern(a.When.Output); why != "" {
			return protocol.CallResult{}, protocol.Lastingf(protocol.CauseInvalidRequest, "%s: %s (%s)", p.Op, why, processRule)
		}
	}
	whole := a.To == toGroup
	target := fmt.Sprintf("the process group of command %s (pid %d%s)", proc.c.Name, proc.pid, proc.where)
	if !whole {
		target = fmt.Sprintf("the program of command %s (pid %d%s)", proc.c.Name, proc.pid, proc.where)
	}
	fact := map[string]any{"command": proc.c.Name, "signal": a.Signal, "running": true}
	var matched time.Time
	waited := ""
	if re != nil {
		at, err := proc.awaitOutput(ctx, re)
		if err != nil {
			return protocol.CallResult{}, err
		}
		matched = at
		waited = fmt.Sprintf(" once its %s matched %q", proc.watched(), re.String())
	}
	running := !proc.exited()
	state := "which was still running"
	switch {
	case running:
	case whole:
		state = "whose program had already exited, so only what it left in the group got it"
	default:
		fact["running"] = false
		return protocol.CallResult{
			Fact:     fact,
			Evidence: protocol.Evidence{Summary: fmt.Sprintf("didn't send SIG%s to %s, which had already exited", a.Signal, target), DurationMS: time.Since(began).Milliseconds()},
		}, nil
	}
	if err := proc.send(a.Signal, whole); err != nil {
		return protocol.CallResult{}, protocol.Errorf(protocol.CauseQueryError, "sending SIG%s to %s failed: %v", a.Signal, target, err)
	}
	fact["running"] = running
	if re != nil {
		delay := time.Since(matched)
		fact["delay_ms"] = delay.Milliseconds()
		state += fmt.Sprintf(", %d ms after the matching output reached the driver", delay.Milliseconds())
	}
	return protocol.CallResult{
		Fact:     fact,
		Evidence: protocol.Evidence{Summary: fmt.Sprintf("sent SIG%s to %s%s, %s", a.Signal, target, waited, state), DurationMS: time.Since(began).Milliseconds()},
	}, nil
}

func (p *process) watched() string {
	if p.tty != nil {
		return "screen"
	}
	return "stdout"
}

func (p *process) awaitOutput(ctx context.Context, re *regexp.Regexp) (time.Time, error) {
	what := p.watched()
	began := time.Now()
	for {
		var at time.Time
		var grew <-chan struct{}
		matched := false
		if p.tty != nil {
			text, wrote, changed := p.tty.text()
			matched, at, grew = re.MatchString(text), wrote, changed
		} else {
			buf, total, changed := p.stdout.view()
			grew = changed
			if re.Match(buf) {
				matched, at = true, p.stdout.arrivalOf(re, buf)
			} else if total > int64(len(buf)) {
				return time.Time{}, protocol.Errorf(protocol.CauseQueryError, "command %s wrote %d bytes to stdout, past the %d the driver keeps, without matching %q, so it can't match any more; no signal was sent (%s)", p.c.Name, total, streamLimit, re.String(), processRule)
			}
		}
		if p.exited() {
			if !matched {
				p.drained()
				matched = p.matches(re)
			}
			if matched {
				return time.Time{}, protocol.Errorf(protocol.CauseQueryError, "command %s %s, though its %s matched %q, before the driver could signal it, so no signal was sent (%s)", p.c.Name, p.endText(), what, re.String(), processRule)
			}
			return time.Time{}, protocol.Errorf(protocol.CauseQueryError, "command %s %s, before its %s matched %q, so no signal was sent (%s)", p.c.Name, p.endText(), what, re.String(), processRule)
		}
		if matched {
			return at, nil
		}
		select {
		case <-grew:
		case <-p.waited:
		case <-ctx.Done():
			read := "cli.output"
			if p.tty != nil {
				read = "cli.screen"
			}
			return time.Time{}, protocol.Errorf(protocol.CauseTimeout, "command %s: its %s didn't match %q in the %d ms until the step's deadline, so no signal was sent; give the step a longer timeout, or read what the program wrote with %s", p.c.Name, what, re.String(), time.Since(began).Milliseconds(), read)
		}
	}
}

func (p *process) drained() {
	t := time.NewTimer(drainGrace)
	defer t.Stop()
	select {
	case <-p.stdout.done:
	case <-t.C:
	}
}

func (p *process) matches(re *regexp.Regexp) bool {
	if p.tty != nil {
		text, _, _ := p.tty.text()
		return re.MatchString(text)
	}
	buf, _, _ := p.stdout.view()
	return re.Match(buf)
}
