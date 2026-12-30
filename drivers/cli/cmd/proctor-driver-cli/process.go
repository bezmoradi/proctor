package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"os/exec"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/bezmoradi/proctor/protocol"
	"github.com/bezmoradi/proctor/protocol/duration"
	"github.com/bezmoradi/proctor/protocol/plural"
)

const (
	opStart       = "start"
	opOutput      = "output"
	opSignal      = "signal"
	opStdin       = "stdin"
	processRule   = "CLI-07"
	maxProcesses  = 16
	maxStartGrace = 5 * time.Second
	reapWait      = 2 * time.Second
	closeBudget   = 10 * time.Second
)

const (
	toGroup   = "group"
	toProgram = "program"
)

var (
	signalNames   = []string{"TERM", "INT", "HUP", "QUIT", "KILL", "USR1", "USR2", "TSTP", "STOP", "CONT"}
	signalTargets = []string{toGroup, toProgram}
)

type process struct {
	id      string
	c       *command
	ops     processOps
	pid     int
	group   int
	where   string
	start   time.Time
	stdout  *capture
	stderr  *capture
	tty     *term
	rpc     *rpcSession
	waited  chan struct{}
	stopped chan struct{}

	killSent sync.Once
	killed9  chan struct{}

	sigMu sync.Mutex
	gone  bool

	phaseMu   sync.Mutex
	phaseText string
	phaseAt   time.Time

	mu       sync.Mutex
	over     bool
	end      time.Time
	exitCode int
	signal   string
	usage    *usage
	timedOut bool
	termed   bool
	killed   bool
	late     bool
	grace    time.Duration

	inMu     sync.Mutex
	in       io.WriteCloser
	inBusy   bool
	inClosed bool
}

type processOps interface {
	signal(name string, whole bool) error
	kill() error
	closeOutput()
	release()
}

type hostOps struct {
	cmd    *exec.Cmd
	keeper *keeper
	group  int
	outR   *os.File
	errR   *os.File
	tty    *term
}

func (h *hostOps) signal(name string, whole bool) error {
	if whole {
		return signalGroup(h.group, name)
	}
	return signalProcess(h.cmd.Process, name)
}

func (h *hostOps) kill() error {
	err := signalGroup(h.group, "KILL")
	if perr := h.cmd.Process.Kill(); err == nil && perr != nil && !errors.Is(perr, os.ErrProcessDone) {
		err = perr
	}
	return err
}

func (h *hostOps) closeOutput() {
	if h.tty != nil {
		h.tty.close()
		return
	}
	_ = h.outR.Close()
	_ = h.errR.Close()
}

func (h *hostOps) release() {
	if h.group > 0 {
		h.keeper.done(h.group)
	}
}

type processes struct {
	mu   sync.Mutex
	open map[string]*process
	next int
}

func (ps *processes) count() int {
	ps.mu.Lock()
	defer ps.mu.Unlock()
	return len(ps.open)
}

func (ps *processes) add(p *process) {
	ps.mu.Lock()
	defer ps.mu.Unlock()
	if ps.open == nil {
		ps.open = map[string]*process{}
	}
	ps.next++
	p.id = fmt.Sprintf("process-%d", ps.next)
	ps.open[p.id] = p
}

func (ps *processes) get(id string) (*process, error) {
	ps.mu.Lock()
	defer ps.mu.Unlock()
	p := ps.open[id]
	if p == nil {
		return nil, protocol.Errorf(protocol.CauseInvalidRequest, "no process the driver started has handle %q; give on the handle that a cli.start earlier in this scenario opened with as (%s)", id, processRule)
	}
	return p, nil
}

func (ps *processes) take(id string) *process {
	ps.mu.Lock()
	defer ps.mu.Unlock()
	p := ps.open[id]
	delete(ps.open, id)
	return p
}

func (ps *processes) stopAll() {
	ps.mu.Lock()
	all := make([]*process, 0, len(ps.open))
	for _, id := range slices.Sorted(maps.Keys(ps.open)) {
		all = append(all, ps.open[id])
	}
	ps.open = nil
	ps.mu.Unlock()
	for _, p := range all {
		_ = p.stop(0)
	}
}

func startProcess(r run, c *command, k *keeper) (*process, error) {
	if err := k.start(); err != nil {
		return nil, fmt.Errorf("%s: %v", noKeeper, err)
	}
	ops := &hostOps{keeper: k}
	p := newProcess(c, ops)
	p.useRPC(r)
	var opened []*os.File
	fail := func(err error) (*process, error) {
		for _, f := range opened {
			_ = f.Close()
		}
		p.release()
		return nil, err
	}
	pipe := func() (*os.File, *os.File, error) {
		rd, wr, err := os.Pipe()
		if err == nil {
			opened = append(opened, rd, wr)
		}
		return rd, wr, err
	}
	cmd := &exec.Cmd{Path: r.path, Args: r.argv, Dir: r.dir, Env: r.env}
	var outR, outW, errR, errW, inR, inW, master, slave *os.File
	var err error
	if r.tty != nil {
		if master, slave, err = openTerminal(r.tty.cols, r.tty.rows); err != nil {
			return fail(fmt.Errorf("the driver can't open a terminal for it: %v", err))
		}
		opened = append(opened, master, slave)
		onTerminal(cmd, slave)
	} else {
		if outR, outW, err = pipe(); err != nil {
			return fail(err)
		}
		if errR, errW, err = pipe(); err != nil {
			return fail(err)
		}
		if inR, inW, err = pipe(); err != nil {
			return fail(err)
		}
		cmd.Stdin, cmd.Stdout, cmd.Stderr = inR, outW, errW
		r.closeReaders(outR, errR)
		ownGroup(cmd)
	}
	if r.offline {
		if err := cutNetwork(cmd); err != nil {
			return fail(err)
		}
	}
	p.start = time.Now()
	if err := cmd.Start(); err != nil {
		return fail(err)
	}
	ops.cmd = cmd
	p.pid = cmd.Process.Pid
	p.group, ops.group = p.pid, p.pid
	if err := k.add(p.pid); err != nil {
		_ = ops.kill()
		_ = cmd.Wait()
		return fail(fmt.Errorf("%s: %v", keeperLost, err))
	}
	var ends []*outputEnd
	if r.tty != nil {
		_ = slave.Close()
		t := newTerm(*r.tty, master, p.stdout)
		t.master = master
		if !r.wrapped {
			t.settings = master
		}
		t.resize = func(cols, rows int) error { return resizeTerminal(master, cols, rows) }
		p.tty, ops.tty, p.in = t, t, ttyInput{t}
		ends = []*outputEnd{newOutputEnd(master)}
		go p.stdout.gather(t, ends[0])
		close(p.stderr.done)
	} else {
		_ = outW.Close()
		_ = errW.Close()
		_ = inR.Close()
		ops.outR, ops.errR = outR, errR
		p.in = inW
		ends = []*outputEnd{newOutputEnd(outR), newOutputEnd(errR)}
		go p.stdout.gather(p.stdoutSink(), ends[0])
		go p.stderr.drain(ends[1])
	}
	go func() {
		_ = cmd.Wait()
		end := time.Now()
		p.programEnded()
		settle(ends...)
		var used *usage
		if !r.wrapped {
			used = resourceUsage(cmd.ProcessState)
		}
		p.exit(end, cmd.ProcessState.ExitCode(), exitSignal(cmd.ProcessState), used)
	}()
	p.feed(r)
	if r.limit > 0 {
		go p.deadline(r.limit, r.grace)
	}
	return p, nil
}

func newProcess(c *command, ops processOps) *process {
	return &process{c: c, ops: ops, waited: make(chan struct{}), stopped: make(chan struct{}), killed9: make(chan struct{}), stdout: newTimedCapture(), stderr: newCapture()}
}

func (p *process) exit(end time.Time, code int, sig string, used *usage) {
	p.mu.Lock()
	p.over = true
	p.end = end
	p.exitCode = code
	p.signal = sig
	p.usage = used
	p.mu.Unlock()
	close(p.waited)
}

func (p *process) feed(r run) {
	if r.stdin == "" && !r.closeStdin {
		return
	}
	p.inBusy = true
	p.inClosed = r.closeStdin
	go func() {
		_, _ = io.WriteString(p.in, r.stdin)
		if r.closeStdin {
			_ = p.in.Close()
		}
		p.inMu.Lock()
		p.inBusy = false
		p.inMu.Unlock()
	}()
}

func (p *process) deadline(limit, grace time.Duration) {
	termGrace := min(grace, limit)
	timer := time.NewTimer(limit - termGrace)
	defer timer.Stop()
	select {
	case <-p.waited:
		return
	case <-p.stopped:
		return
	case <-timer.C:
	}
	if !p.overLimit(func() { p.timedOut, p.termed, p.grace = true, termGrace > 0, termGrace }) {
		return
	}
	if termGrace > 0 {
		_ = p.terminate()
		hard := time.NewTimer(termGrace)
		defer hard.Stop()
		select {
		case <-p.waited:
			return
		case <-p.stopped:
			return
		case <-hard.C:
		}
	}
	if p.overLimit(func() { p.killed = true }) {
		_ = p.kill()
	}
}

func (p *process) programEnded() {
	p.mu.Lock()
	p.over = true
	p.mu.Unlock()
}

func (p *process) hasEnded() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.over
}

func (p *process) overLimit(record func()) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.over {
		return false
	}
	record()
	return true
}

func (p *process) kill() error {
	p.sigMu.Lock()
	defer p.sigMu.Unlock()
	if p.gone {
		return nil
	}
	return p.ops.kill()
}

func (p *process) setPhase(text string) {
	p.phaseMu.Lock()
	p.phaseText, p.phaseAt = text, time.Now()
	p.phaseMu.Unlock()
}

func (p *process) phase() (string, time.Duration) {
	p.phaseMu.Lock()
	defer p.phaseMu.Unlock()
	return p.phaseText, time.Since(p.phaseAt)
}

func (p *process) send(name string, whole bool) error {
	p.sigMu.Lock()
	defer p.sigMu.Unlock()
	if p.gone {
		return nil
	}
	return p.ops.signal(name, whole)
}

func (p *process) terminate() error {
	if err := p.send("TERM", true); err != nil {
		return err
	}
	return p.send("CONT", true)
}

func (p *process) exited() bool {
	select {
	case <-p.waited:
		return true
	default:
		return false
	}
}

func (p *process) stop(grace time.Duration) error {
	failed, others := p.halt(grace)
	if problems := append(failed, others...); len(problems) > 0 {
		return protocol.Errorf(protocol.CauseDriverFailed, "command %s: %s (%s)", p.c.Name, strings.Join(problems, "; "), processRule)
	}
	return nil
}

func (p *process) halt(grace time.Duration) (failed, others []string) {
	select {
	case <-p.stopped:
	default:
		close(p.stopped)
	}
	if !p.exited() && grace > 0 {
		p.setPhase("sending SIGTERM, then SIGCONT, to its process group" + p.where)
		began := time.Now()
		if err := p.terminate(); err != nil {
			if !errors.Is(err, errContainerEnded) {
				failed = append(failed, fmt.Sprintf("its SIGTERM or the SIGCONT after it failed after %d ms: %v", time.Since(began).Milliseconds(), err))
			}
		} else {
			p.setPhase(fmt.Sprintf("waiting up to its grace of %s for it to exit after SIGTERM", duration.Format(grace)))
			t := time.NewTimer(grace)
			select {
			case <-p.waited:
			case <-t.C:
			}
			t.Stop()
		}
	}
	p.setPhase("sending SIGKILL to its process group" + p.where)
	began := time.Now()
	killErr := p.kill()
	if errors.Is(killErr, errContainerEnded) {
		killErr = nil
	}
	if killErr != nil {
		failed = append(failed, fmt.Sprintf("its SIGKILL failed after %d ms, so what it started may still run until the driver ends and its keeper kills the group: %v", time.Since(began).Milliseconds(), killErr))
	}
	p.setPhase("waiting for it to end after SIGKILL")
	t := time.NewTimer(reapWait)
	defer t.Stop()
	select {
	case <-p.waited:
	case <-t.C:
		others = append(others, fmt.Sprintf("the program (pid %d%s) didn't end within %s of SIGKILL", p.pid, p.where, duration.Format(reapWait)))
	}
	p.inMu.Lock()
	p.inClosed = true
	_ = p.in.Close()
	p.inMu.Unlock()
	if killErr == nil {
		p.release()
	} else {
		p.sigMu.Lock()
		p.gone = true
		p.sigMu.Unlock()
	}
	p.setPhase("waiting for its stdout and stderr to close")
	drained := time.NewTimer(drainGrace)
	defer drained.Stop()
	held := false
	for _, c := range []*capture{p.stdout, p.stderr} {
		select {
		case <-c.done:
		case <-drained.C:
			if c.ended() {
				continue
			}
			held = true
			p.ops.closeOutput()
			<-c.done
		}
	}
	p.ops.closeOutput()
	if held {
		others = append(others, fmt.Sprintf("after its process group was killed, something%s still held its stdout or stderr open: a process that left the group, as setsid does, may still run, and the driver can't stop it; keep the started program and what it starts in its process group", p.where))
	}
	return failed, others
}

func (p *process) release() {
	p.sigMu.Lock()
	p.gone = true
	p.sigMu.Unlock()
	p.ops.release()
}

func (p *process) fact() (map[string]any, string) {
	exited := p.exited()
	p.mu.Lock()
	end, code, sig, used, timedOut, killed, late := p.end, p.exitCode, p.signal, p.usage, p.timedOut, p.killed, p.late
	p.mu.Unlock()
	if !exited {
		end = time.Now()
	}
	stdout, stdoutTotal, stdoutDone := p.stdout.snapshot()
	stderr, stderrTotal, stderrDone := p.stderr.snapshot()
	ran := end.Sub(p.start)
	fact := map[string]any{
		"command":     p.c.Name,
		"exited":      exited,
		"duration_ms": ran.Milliseconds(),
		"timed_out":   timedOut,
		"killed":      killed,
	}
	addStreams(fact, stdout, stdoutTotal, stdoutDone, stderr, stderrTotal, stderrDone, exited && stdoutDone, late)
	state := fmt.Sprintf("is running after %d ms", ran.Milliseconds())
	if exited {
		fact["exit_code"] = code
		used.add(fact)
		state = fmt.Sprintf("exited %d after %d ms", code, ran.Milliseconds())
		if sig != "" {
			fact["signal"] = sig
			state = fmt.Sprintf("was ended by SIG%s after %d ms", sig, ran.Milliseconds())
		}
		if timedOut {
			state += fmt.Sprintf(", stopped at its timeout of %s", duration.Format(p.c.limit))
		}
	}
	return fact, fmt.Sprintf("command %s (pid %d%s) %s; stdout %s, stderr %s", p.c.Name, p.pid, p.where, state, plural.Count(int(stdoutTotal), "byte"), plural.Count(int(stderrTotal), "byte"))
}

func (p *process) write(ctx context.Context, text string, closeAfter bool) (int, error) {
	p.inMu.Lock()
	switch {
	case p.inClosed:
		p.inMu.Unlock()
		return 0, protocol.Lastingf(protocol.CauseInvalidRequest, "command %s: its stdin is already closed, by an earlier cli.stdin with close: true or by cli.start with close_stdin: true; write all its text before the step that closes it (%s)", p.c.Name, processRule)
	case p.inBusy:
		p.inMu.Unlock()
		return 0, protocol.Errorf(protocol.CauseInvalidRequest, "command %s hasn't read all of the stdin an earlier step wrote yet; wait for its output before writing more (%s)", p.c.Name, processRule)
	}
	p.inBusy = true
	if closeAfter {
		p.inClosed = true
	}
	p.inMu.Unlock()
	type result struct {
		n   int
		err error
	}
	done := make(chan result, 1)
	go func() {
		n, err := io.WriteString(p.in, text)
		if closeAfter {
			if cerr := p.in.Close(); err == nil && !errors.Is(cerr, os.ErrClosed) {
				err = cerr
			}
		}
		p.inMu.Lock()
		p.inBusy = false
		p.inMu.Unlock()
		done <- result{n, err}
	}()
	select {
	case r := <-done:
		if r.err != nil {
			return r.n, protocol.Errorf(protocol.CauseQueryError, "command %s: writing its stdin failed after %d of %s, as when the program has closed its stdin or exited: %v", p.c.Name, r.n, plural.Count(len(text), "byte"), r.err)
		}
		return r.n, nil
	case <-ctx.Done():
		return 0, protocol.Errorf(protocol.CauseTimeout, "command %s didn't read the %s written to its stdin before the step's deadline; the rest is written as it reads", p.c.Name, plural.Count(len(text), "byte"))
	}
}

func startCommands(commands map[string]*command) []string {
	var out []string
	for _, name := range slices.Sorted(maps.Keys(commands)) {
		if commands[name].Start {
			out = append(out, name)
		}
	}
	return out
}

func terminalCommands(commands map[string]*command) []string {
	var out []string
	for _, name := range slices.Sorted(maps.Keys(commands)) {
		if commands[name].Terminal {
			out = append(out, name)
		}
	}
	return out
}
