package main

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/bezmoradi/proctor/protocol"
	"github.com/bezmoradi/proctor/protocol/duration"
)

const (
	containerKeeperArg = "-container-keeper"
	startWait          = 30 * time.Second
	statePoll          = 50 * time.Millisecond
	signalTimeout      = 10 * time.Second
	slowDocker         = time.Second
	answerMargin       = 500 * time.Millisecond
	markedStatePoll    = time.Second
	deliveryWait       = 10 * time.Second
	lateWait           = 30 * time.Second
	lateStopWait       = time.Second
	noCode             = -1
)

type containerOps struct {
	t     *containerTarget
	p     *process
	group int
	a     *attached
	tty   *term
}

var errContainerEnded = errors.New("the container has stopped, so nothing in it still runs")

func (o *containerOps) signal(name string, whole bool) error {
	ctx, cancel := context.WithTimeout(context.Background(), signalTimeout)
	defer cancel()
	var err error
	switch {
	case !whole:
		err = o.t.kill(ctx, programKillScript, name, o.p.pid)
	case name == "KILL" && !o.p.exited():
		err = o.t.kill(ctx, killAllScript, name, o.group, o.p.pid)
	default:
		err = o.t.kill(ctx, killScript, name, o.group)
	}
	if err != nil && ctx.Err() == nil && o.t.ended(ctx) {
		return fmt.Errorf("%w: %v", errContainerEnded, err)
	}
	return err
}

func (o *containerOps) kill() error {
	o.p.killSent.Do(func() { close(o.p.killed9) })
	return o.signal("KILL", true)
}

func (o *containerOps) closeOutput() {
	_ = o.a.conn.Close()
	if o.tty != nil {
		o.tty.close()
	}
}

func (o *containerOps) release() {
	if o.group > 0 {
		o.t.keeper.done(o.group)
	}
}

type stdinConn struct {
	a    *attached
	once sync.Once
}

func (s *stdinConn) Write(b []byte) (int, error) {
	return s.a.conn.Write(b)
}

func (s *stdinConn) Close() error {
	err := os.ErrClosed
	s.once.Do(func() { err = s.a.CloseWrite() })
	return err
}

type started struct {
	group   int
	program int
}

type pidSplit struct {
	out  io.Writer
	head []byte
	done bool
	pids chan started
}

func (s *pidSplit) Write(b []byte) (int, error) {
	if s.done {
		return s.out.Write(b)
	}
	s.head = append(s.head, b...)
	line, rest, whole := bytes.Cut(s.head, []byte{'\n'})
	if !whole {
		return len(b), nil
	}
	var got started
	if _, err := fmt.Sscanf(strings.TrimSuffix(string(line), "\r"), "%d %d", &got.group, &got.program); err == nil && got.group > 0 && got.program > 0 {
		s.pids <- got
	}
	s.finish()
	if len(rest) == 0 {
		return len(b), nil
	}
	if _, err := s.out.Write(rest); err != nil {
		return 0, err
	}
	return len(b), nil
}

func (s *pidSplit) finish() {
	if !s.done {
		s.done = true
		close(s.pids)
	}
}

func (d *driver) startContainer(ctx context.Context, r run, c *command) (*process, error) {
	t := d.target
	if err := t.keeper.start(); err != nil {
		return nil, fmt.Errorf("the driver can't start the keeper that stops what it started in the container if the driver ends: %v", err)
	}
	cctx, cancel := context.WithTimeout(ctx, startWait)
	defer cancel()
	e := r.entry
	if e == nil {
		var err error
		if e, err = t.secondEntry(cctx, r); err != nil {
			return nil, err
		}
	} else if cctx.Err() != nil {
		return nil, errNoAnswer
	}
	var marked []byte
	poll := statePoll
	if r.tty == nil {
		marked, poll = []byte(e.mark), markedStatePoll
	}
	ops := &containerOps{t: t}
	p := newProcess(c, ops)
	ops.p = p
	p.useRPC(r)
	p.where = " in " + t.describe()
	p.start = time.Now()
	type opened struct {
		a   *attached
		err error
	}
	opening := make(chan opened, 1)
	if e.a != nil {
		if err := e.launch(r.path); err != nil {
			if gone := t.current(cctx); gone != nil {
				return nil, gone
			}
			return nil, t.api.transportError(err)
		}
		opening <- opened{a: e.a}
	} else {
		go func() {
			a, err := t.api.attach(context.WithoutCancel(ctx), e.execID, r.tty != nil, startWait+lateWait)
			opening <- opened{a, err}
		}()
	}
	var a *attached
	select {
	case o := <-opening:
		if o.err != nil {
			return nil, o.err
		}
		a = o.a
	case <-cctx.Done():
		t.late.Go(func() {
			o := <-opening
			if o.err != nil {
				return
			}
			ops.a = o.a
			split := &pidSplit{out: io.Discard, pids: make(chan started, 1)}
			go func() {
				if r.tty != nil {
					_, _ = io.Copy(split, o.a.rd)
				} else {
					_ = o.a.demux(split, io.Discard)
				}
				split.finish()
			}()
			p.stopLate(ops, split.pids)
		})
		return nil, p.startedLate(ops, started{})
	}
	ops.a = a
	p.in = &stdinConn{a: a}
	sink := p.stdoutSink()
	if r.tty != nil {
		tt := newTerm(*r.tty, &stdinConn{a: a}, p.stdout)
		tt.resize = func(cols, rows int) error {
			ctx, cancel := context.WithTimeout(context.Background(), apiTimeout)
			defer cancel()
			return t.api.resize(ctx, e.execID, cols, rows)
		}
		p.tty, ops.tty, p.in, sink = tt, tt, ttyInput{tt}, tt
	}
	codes := make(chan int, 2)
	out := &markedOutput{out: sink, mark: marked, code: codes}
	errOut := &markedOutput{out: p.stderr, mark: marked, code: codes}
	split := &pidSplit{out: out, pids: make(chan started, 1)}
	ended := make(chan struct{})
	go func() {
		if r.tty != nil {
			_, _ = io.Copy(split, a.rd)
		} else {
			_ = a.demux(split, errOut)
		}
		split.finish()
		out.flush()
		errOut.flush()
		close(p.stdout.done)
		close(p.stderr.done)
		close(ended)
	}()
	var pids started
	select {
	case pids = <-split.pids:
	case <-cctx.Done():
	}
	late := cctx.Err() != nil
	if late && pids.program == 0 {
		if p.tty != nil {
			p.tty.close()
		}
		t.late.Go(func() { p.stopLate(ops, split.pids) })
		return nil, p.startedLate(ops, pids)
	}
	if late || pids.program == 0 {
		if p.tty != nil {
			p.tty.close()
		}
		_ = a.conn.Close()
		<-ended
		if late {
			return nil, p.startedLate(ops, pids)
		}
		if gone := t.current(cctx); gone != nil {
			return nil, gone
		}
		said, _, _ := p.stderr.snapshot()
		if r.tty != nil {
			said, _, _ = p.stdout.snapshot()
		}
		msg := strings.Join(strings.Fields(strings.ToValidUTF8(string(said), "?")), " ")
		if len(msg) > 300 {
			msg = msg[:300] + "..."
		}
		if msg == "" && r.entry != nil {
			return nil, protocol.Errorf(protocol.CauseUnreachable, "%s in %s, which had checked the program, ended before it started it; the container may have stopped or be restarting, so keep it running while Proctor runs (%s)", containerShell, t.describe(), connectionRule)
		}
		if msg == "" {
			msg = "no message"
		}
		return nil, fmt.Errorf("%s in %s didn't start the program (%s); the driver needs %s in the container, a POSIX shell, to start a command", containerShell, t.describe(), msg, containerShell)
	}
	p.pid, p.group, ops.group = pids.program, pids.group, pids.group
	if err := t.keeper.add(p.group); err != nil {
		_ = ops.kill()
		_ = a.conn.Close()
		return nil, fmt.Errorf("%s: %v", keeperLost, err)
	}
	go p.waitExec(t, e.execID, poll, codes, ended)
	p.feed(r)
	if r.limit > 0 {
		go p.deadline(r.limit, r.grace)
	}
	return p, nil
}

func (p *process) startedLate(ops *containerOps, pids started) error {
	left := "; if Docker still starts it, the driver kills it, unless the driver has ended by then"
	if pids.program != 0 {
		left = ""
		p.pid, p.group, ops.group = pids.program, pids.group, pids.group
		if err := ops.kill(); err != nil && !errors.Is(err, errContainerEnded) {
			left = fmt.Sprintf("; it had just started, and stopping it failed: %v", err)
		}
	}
	return protocol.Errorf(protocol.CauseTimeout, "command %s: the program hadn't started%s by the step's deadline, or within %s%s", p.c.Name, p.where, duration.Format(startWait), left)
}

func (p *process) stopLate(ops *containerOps, coming <-chan started) {
	_ = ops.a.conn.SetDeadline(time.Now().Add(lateWait))
	if pids := <-coming; pids.program != 0 {
		p.pid, p.group, ops.group = pids.program, pids.group, pids.group
		if err := ops.kill(); err != nil && !errors.Is(err, errContainerEnded) {
			fmt.Fprintf(os.Stderr, "cli driver: command %s started after its step had ended, and stopping it failed: %v\n", p.c.Name, err)
		}
	}
	_ = ops.a.conn.Close()
}

func (t *containerTarget) stopLateStarts() {
	done := make(chan struct{})
	go func() {
		t.late.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(lateStopWait):
		fmt.Fprintf(os.Stderr, "cli driver: Docker hasn't answered yet whether it started a program in %s after its step had ended, so one may still run there\n", t.describe())
	}
}

type execAnswer struct {
	at    time.Time
	state execState
	err   error
}

func (p *process) waitExec(t *containerTarget, execID string, poll time.Duration, codes <-chan int, ended <-chan struct{}) {
	tick := time.NewTicker(poll)
	defer tick.Stop()
	answers := make(chan execAnswer, 1)
	asking := false
	marks, own := 0, noCode
	closed := ended
	for {
		var answer execAnswer
		select {
		case own = <-codes:
			p.programEnded()
			if marks++; marks == 2 {
				p.exit(time.Now(), own, "", nil)
				return
			}
			continue
		case answer = <-answers:
			asking = false
		case <-tick.C:
		case <-closed:
			closed = nil
		}
		switch {
		case answer.at.IsZero():
			if !asking {
				asking = true
				go func() {
					ctx, cancel := context.WithTimeout(context.Background(), apiTimeout)
					defer cancel()
					st, err := t.api.state(ctx, execID)
					answers <- execAnswer{time.Now(), st, err}
				}()
			}
		case answer.err == nil && !answer.state.Running && answer.state.ExitCode != nil:
			p.programEnded()
			own = p.awaitOutputEnd(2-marks, own, codes, ended)
			if own == noCode {
				own = *answer.state.ExitCode
			}
			p.exit(answer.at, own, "", nil)
			return
		case errors.Is(answer.err, errNoContainer):
			select {
			case own = <-codes:
			default:
			}
			p.exit(answer.at, own, "", nil)
			return
		}
	}
}

func (p *process) awaitOutputEnd(marks, own int, codes <-chan int, ended <-chan struct{}) int {
	limit := time.NewTimer(deliveryWait)
	defer limit.Stop()
	var killed <-chan time.Time
	sent := p.killed9
	for marks > 0 {
		select {
		case own = <-codes:
			marks--
			continue
		case <-ended:
			select {
			case own = <-codes:
			default:
			}
			return own
		case <-sent:
			sent = nil
			t := time.NewTimer(drainGrace)
			defer t.Stop()
			killed = t.C
			continue
		case <-killed:
		case <-limit.C:
		}
		p.mu.Lock()
		p.late = true
		p.mu.Unlock()
		return own
	}
	return own
}

func (p *process) endText() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.exited() {
		return fmt.Sprintf("exited %d after %d ms%s", p.exitCode, p.end.Sub(p.start).Milliseconds(), p.where)
	}
	return fmt.Sprintf("was still running%s %d ms after it started", p.where, time.Since(p.start).Milliseconds())
}

func (d *driver) runInContainer(ctx context.Context, r run, c *command, began time.Time) (outcome, error) {
	r.closeStdin = true
	p, err := d.startContainer(ctx, r, c)
	if err != nil {
		return outcome{}, err
	}
	select {
	case <-p.waited:
	case <-ctx.Done():
		p.overLimit(func() { p.timedOut, p.killed = true, true })
	}
	stopping := time.Now()
	answerBy := stopping.Add(signalTimeout)
	if dl, ok := ctx.Deadline(); ok {
		answerBy = dl.Add(answerMargin)
	}
	halted := make(chan []string, 1)
	go func() {
		failed, _ := p.halt(0)
		halted <- failed
	}()
	t := time.NewTimer(time.Until(answerBy))
	defer t.Stop()
	var failed []string
	select {
	case failed = <-halted:
	case <-t.C:
		what, since := p.phase()
		return outcome{}, protocol.Errorf(protocol.CauseDriverFailed, "command %s %s, but stopping what it left in its process group didn't finish by the step's deadline: it was %s, for %d ms; the driver goes on stopping it, and its keeper kills the group when the driver ends (%s)", c.Name, p.endText(), what, since.Milliseconds(), processRule)
	}
	if len(failed) > 0 {
		return outcome{}, protocol.Errorf(protocol.CauseDriverFailed, "command %s %s, but the driver couldn't stop what it left in its process group: %s (%s)", c.Name, p.endText(), strings.Join(failed, "; "), processRule)
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	end, code := p.end, p.exitCode
	if !p.exited() {
		end, code = time.Now(), -1
	}
	stdout, stdoutTotal, _ := p.stdout.snapshot()
	stderr, stderrTotal, _ := p.stderr.snapshot()
	return outcome{
		exitCode:    code,
		duration:    end.Sub(p.start),
		before:      p.start.Sub(began),
		after:       time.Since(stopping),
		timedOut:    p.timedOut,
		termed:      p.termed,
		killed:      p.killed,
		grace:       p.grace,
		late:        p.late,
		stdout:      stdout,
		stderr:      stderr,
		stdoutTotal: stdoutTotal,
		stderrTotal: stderrTotal,
	}, nil
}

func containerKeeperChild(socket, id string) int {
	ignoreStops()
	t := &containerTarget{name: id, socket: socket, api: newEngine(socket)}
	t.info.ID = id
	live := map[int]bool{}
	sc := bufio.NewScanner(os.Stdin)
	for sc.Scan() {
		line := sc.Text()
		if len(line) < 2 {
			continue
		}
		n, err := strconv.Atoi(line[1:])
		if err != nil || n < 1 {
			continue
		}
		switch line[0] {
		case '+':
			live[n] = true
		case '-':
			delete(live, n)
		}
	}
	for group := range live {
		ctx, cancel := context.WithTimeout(context.Background(), signalTimeout)
		_ = t.kill(ctx, killScript, "KILL", group)
		cancel()
	}
	return 0
}
