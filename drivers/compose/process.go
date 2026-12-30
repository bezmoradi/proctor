package compose

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/bezmoradi/proctor/protocol"
	"github.com/bezmoradi/proctor/protocol/duration"
	"github.com/bezmoradi/proctor/protocol/plural"
)

const (
	maxProcesses = 16
	startPoll    = 100 * time.Millisecond
)

var signalNames = []string{"TERM", "INT", "HUP", "QUIT", "KILL", "USR1", "USR2"}

type processes struct {
	mu   sync.Mutex
	open map[string]*proc
	next int
}

func (ps *processes) count() int {
	ps.mu.Lock()
	defer ps.mu.Unlock()
	return len(ps.open)
}

func (ps *processes) add(p *proc) {
	ps.mu.Lock()
	defer ps.mu.Unlock()
	if ps.open == nil {
		ps.open = map[string]*proc{}
	}
	ps.next++
	p.id = fmt.Sprintf("job-%d", ps.next)
	ps.open[p.id] = p
}

func (ps *processes) get(id string) (*proc, error) {
	ps.mu.Lock()
	defer ps.mu.Unlock()
	p := ps.open[id]
	if p == nil {
		return nil, protocol.Errorf(protocol.CauseInvalidRequest, "no job the driver started has handle %q; name the as of an earlier start step with on (%s)", id, processRule)
	}
	return p, nil
}

func (ps *processes) take(id string) *proc {
	ps.mu.Lock()
	defer ps.mu.Unlock()
	p := ps.open[id]
	delete(ps.open, id)
	return p
}

func (ps *processes) stopAll() {
	ps.mu.Lock()
	all := make([]*proc, 0, len(ps.open))
	for _, id := range slices.Sorted(maps.Keys(ps.open)) {
		all = append(all, ps.open[id])
	}
	ps.open = nil
	ps.mu.Unlock()
	for _, p := range all {
		_ = p.close(0)
	}
}

func (d *Driver) callStart(ctx context.Context, p protocol.CallParams) (protocol.CallResult, error) {
	began := time.Now()
	pr, err := d.prepare(p)
	if err != nil {
		return protocol.CallResult{}, err
	}
	j := pr.j
	switch {
	case !j.Start:
		return protocol.CallResult{}, protocol.Lastingf(protocol.CauseInvalidRequest, "job %s isn't declared with start: true, so a step can only run it, with the %s operation; add start: true to the job in the policy (%s)", j.Name, OpRun, processRule)
	case d.procs.count() >= maxProcesses:
		return protocol.CallResult{}, protocol.Errorf(protocol.CauseInvalidRequest, "the scenario already has %d jobs running that steps started, the most it may have; each stops when the scenario ends, so split the scenario or start fewer jobs (%s)", maxProcesses, processRule)
	}
	proc, err := d.launch(pr)
	if err != nil {
		return protocol.CallResult{}, err
	}
	if j.limit > 0 {
		go proc.deadline(j.limit, min(j.grace, j.limit/2))
	} else {
		close(proc.timer)
	}
	image, err := proc.running(ctx)
	if err != nil {
		_ = proc.close(0)
		return protocol.CallResult{}, err
	}
	d.procs.add(proc)
	lifetime := "until the scenario ends"
	if j.limit > 0 {
		lifetime = fmt.Sprintf("until the scenario ends or its timeout of %s", duration.Format(j.limit))
	}
	return protocol.CallResult{
		Fact:   map[string]any{"job": j.Name, "service": pr.svc.name, "image": image, "started": true},
		Handle: proc.id,
		Evidence: protocol.Evidence{
			Summary:        fmt.Sprintf("job %s started in container %s, which runs %s", j.Name, proc.name, lifetime),
			RequestExcerpt: requestExcerpt(pr.svc.name, pr.args, pr.a.Stdin),
			DurationMS:     time.Since(began).Milliseconds(),
		},
	}, nil
}

func (p *proc) running(ctx context.Context) (string, error) {
	tick := time.NewTicker(startPoll)
	defer tick.Stop()
	for {
		ended := p.exited()
		if st, err := inspect(p.d.docker, p.name); err == nil && !st.started.IsZero() {
			if p.svc.pin != "" && st.image != p.svc.pin {
				return "", protocol.Errorf(protocol.CauseQueryError, "job %s: its container runs image %s, not %s, the image the binding pins", p.j.Name, st.image, p.svc.pin)
			}
			return st.image, nil
		} else if ended {
			if err != nil && !errors.Is(err, errNoContainer) {
				return "", protocol.Errorf(protocol.CauseQueryError, "job %s: its container can't be inspected: %v", p.j.Name, err)
			}
			stderr, _ := p.stderr.result()
			reason := "Docker gave no reason"
			if err != nil {
				reason = err.Error()
			} else if st.err != "" {
				reason = st.err
			}
			return "", protocol.Errorf(protocol.CauseQueryError, "job %s: docker compose run started no container: %s", p.j.Name, lastLine(string(stderr), reason))
		}
		select {
		case <-ctx.Done():
			return "", protocol.Errorf(protocol.CauseTimeout, "job %s: its container hadn't started by the step's deadline", p.j.Name)
		case <-tick.C:
		case <-p.waited:
		}
	}
}

type signalArgs struct {
	Signal string `json:"signal"`
}

func (d *Driver) callProcess(ctx context.Context, p protocol.CallParams) (protocol.CallResult, error) {
	began := time.Now()
	if p.Handle == "" {
		return protocol.CallResult{}, protocol.Lastingf(protocol.CauseInvalidRequest, "%s works on a job a %s opened; name it with on (%s)", p.Op, OpStart, processRule)
	}
	proc, err := d.procs.get(p.Handle)
	if err != nil {
		return protocol.CallResult{}, err
	}
	if p.Op == OpSignal {
		var a signalArgs
		if err := protocol.Decode(p.Args, &a); err != nil || !slices.Contains(signalNames, a.Signal) {
			return protocol.CallResult{}, protocol.Lastingf(protocol.CauseInvalidRequest, "%s: with.signal must be one of %s (%s)", p.Op, strings.Join(signalNames, ", "), processRule)
		}
		running := !proc.exited()
		state := "whose container had already exited, so nothing got it"
		if running {
			if err := quick(d.docker, "kill", "--signal", a.Signal, proc.name); err != nil {
				if !proc.ended() {
					return protocol.CallResult{}, protocol.Errorf(protocol.CauseQueryError, "job %s: sending SIG%s to container %s failed: %v", proc.j.Name, a.Signal, proc.name, err)
				}
				running = false
			} else {
				state = "which was still running"
			}
		}
		return protocol.CallResult{Fact: map[string]any{"job": proc.j.Name, "signal": a.Signal, "running": running}, Evidence: protocol.Evidence{
			Summary:    fmt.Sprintf("sent SIG%s to the container of job %s, %s", a.Signal, proc.j.Name, state),
			DurationMS: time.Since(began).Milliseconds(),
		}}, nil
	}
	if p.Args != nil {
		if m, isObject := p.Args.(map[string]any); !isObject || len(m) > 0 {
			return protocol.CallResult{}, protocol.Lastingf(protocol.CauseInvalidRequest, "%s takes no with (%s)", p.Op, processRule)
		}
	}
	fact := map[string]any{"job": proc.j.Name, "service": proc.svc.name}
	if !proc.exited() {
		proc.mu.Lock()
		timedOut, killed := proc.timedOut, proc.killed
		proc.mu.Unlock()
		stdout, stdoutTotal := proc.stdout.result()
		stderr, stderrTotal := proc.stderr.result()
		duration := time.Since(proc.began)
		fact["image"] = proc.image()
		fact["exited"] = false
		fact["duration_ms"] = duration.Milliseconds()
		fact["timed_out"] = timedOut
		fact["killed"] = killed
		addStreams(fact, stdout, stdoutTotal, stderr, stderrTotal, false)
		return protocol.CallResult{Fact: fact, Evidence: protocol.Evidence{
			Summary:         fmt.Sprintf("job %s is running after %d ms; stdout %s, stderr %s", proc.j.Name, duration.Milliseconds(), plural.Count(int(stdoutTotal), "byte"), plural.Count(int(stderrTotal), "byte")),
			ResponseExcerpt: responseExcerpt(outcome{stdout: stdout, stderr: stderr}),
			DurationMS:      time.Since(began).Milliseconds(),
		}}, nil
	}
	out, err := proc.finish(ctx)
	if err != nil {
		return protocol.CallResult{}, err
	}
	fact["image"] = out.image
	fact["exited"] = true
	fact["exit_code"] = out.exitCode
	fact["duration_ms"] = out.duration.Milliseconds()
	fact["timed_out"] = out.timedOut
	fact["killed"] = out.killed
	fact["oom_killed"] = out.oomKilled
	addStreams(fact, out.stdout, out.stdoutTotal, out.stderr, out.stderrTotal, true)
	out.addOutputs(fact)
	state := fmt.Sprintf("exited %d after %d ms", out.exitCode, out.duration.Milliseconds())
	if out.timedOut {
		state += fmt.Sprintf(", stopped at its timeout of %s", duration.Format(proc.j.limit))
	}
	return protocol.CallResult{Fact: fact, Evidence: protocol.Evidence{
		Summary:         fmt.Sprintf("job %s %s; stdout %s, stderr %s", proc.j.Name, state, plural.Count(int(out.stdoutTotal), "byte"), plural.Count(int(out.stderrTotal), "byte")),
		ResponseExcerpt: responseExcerpt(out),
		DurationMS:      time.Since(began).Milliseconds(),
	}}, nil
}

func (p *proc) image() string {
	if p.svc.pin != "" {
		return p.svc.pin
	}
	if st, err := inspect(p.d.docker, p.name); err == nil {
		return st.image
	}
	return ""
}

func (p *proc) close(grace time.Duration) error {
	p.stopMu.Do(func() { close(p.stopped) })
	if !p.exited() && grace > 0 {
		_ = quick(p.d.docker, "kill", "--signal", p.stopSignal(), p.name)
		t := time.NewTimer(grace)
		select {
		case <-p.waited:
		case <-t.C:
		}
		t.Stop()
	}
	var problems []string
	if !p.exited() {
		_ = quick(p.d.docker, "kill", p.name)
		if !p.reap() {
			problems = append(problems, fmt.Sprintf("its docker compose run client didn't end within %s of being killed", duration.Format(2*clientGrace)))
		}
	}
	if p.logw != nil {
		p.logw.flush()
	}
	if err := quick(p.d.docker, "rm", "--force", "--volumes", p.name); err != nil {
		problems = append(problems, fmt.Sprintf("its container %s couldn't be removed: %v; the driver's watcher removes it when the driver ends", p.name, err))
	}
	p.sayIfLeft("folder "+p.dir, os.RemoveAll(p.dir))
	if len(problems) > 0 {
		return protocol.Errorf(protocol.CauseDriverFailed, "job %s: %s (%s)", p.j.Name, strings.Join(problems, "; "), processRule)
	}
	return nil
}
