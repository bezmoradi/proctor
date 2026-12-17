package main

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/bezmoradi/proctor/protocol"
)

const (
	containerKeeperArg = "-container-keeper"
	startWait          = 30 * time.Second
	statePoll          = 50 * time.Millisecond
	signalTimeout      = 10 * time.Second
	slowDocker         = time.Second
	answerMargin       = 500 * time.Millisecond
)

type containerOps struct {
	t     *containerTarget
	group int
	a     *attached
	tty   *term
}

var errContainerEnded = errors.New("the container has stopped, so nothing in it still runs")

func (o *containerOps) signal(name string, whole bool) error {
	ctx, cancel := context.WithTimeout(context.Background(), signalTimeout)
	defer cancel()
	err := o.t.kill(ctx, o.group, name, whole)
	if err != nil && ctx.Err() == nil && o.t.ended(ctx) {
		return fmt.Errorf("%w: %v", errContainerEnded, err)
	}
	return err
}

func (o *containerOps) kill() error {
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
		o.t.keeperDone(o.group)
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

type pidSplit struct {
	out  io.Writer
	head []byte
	done bool
	pid  chan int
}

func (s *pidSplit) Write(b []byte) (int, error) {
	if s.done {
		return s.out.Write(b)
	}
	n := len(b)
	before, after, ok := bytes.Cut(b, []byte{'\n'})
	if !ok {
		if len(s.head)+len(b) > 32 {
			s.done = true
			close(s.pid)
			return s.out.Write(append(s.head, b...))
		}
		s.head = append(s.head, b...)
		return n, nil
	}
	s.head = bytes.TrimSuffix(append(s.head, before...), []byte{'\r'})
	s.done = true
	if pid, err := strconv.Atoi(string(s.head)); err == nil && pid > 0 {
		s.pid <- pid
	}
	close(s.pid)
	if _, err := s.out.Write(after); err != nil {
		return 0, err
	}
	return n, nil
}

func (d *driver) startContainer(ctx context.Context, r run, c *command) (*process, error) {
	t := d.target
	if err := t.ensureKeeper(); err != nil {
		return nil, fmt.Errorf("the driver can't start the keeper that stops what it started in the container if the driver ends: %v", err)
	}
	cctx, cancel := context.WithTimeout(ctx, startWait)
	defer cancel()
	cmd := append([]string{containerShell, "-c", launchScript, "proctor-launch", r.path}, r.argv[1:]...)
	execID, err := t.api.create(cctx, t.id(), cmd, r.env, r.dir, r.tty)
	if err != nil {
		return nil, err
	}
	ops := &containerOps{t: t}
	p := newProcess(c, ops)
	p.useRPC(r)
	p.where = " in " + t.describe()
	p.start = time.Now()
	a, err := t.api.attach(cctx, execID, r.tty != nil)
	if err != nil {
		return nil, err
	}
	ops.a = a
	p.in = &stdinConn{a: a}
	outR, outW := io.Pipe()
	errR, errW := io.Pipe()
	var sink io.Writer = outW
	if r.tty != nil {
		tt := newTerm(*r.tty, &stdinConn{a: a}, outW)
		tt.resize = func(cols, rows int) error {
			ctx, cancel := context.WithTimeout(context.Background(), apiTimeout)
			defer cancel()
			return t.api.resize(ctx, execID, cols, rows)
		}
		p.tty, ops.tty, p.in, sink = tt, tt, ttyInput{tt}, tt
	}
	split := &pidSplit{out: sink, pid: make(chan int, 1)}
	ended := make(chan struct{})
	go func() {
		if r.tty != nil {
			_, _ = io.Copy(split, a.rd)
		} else {
			_ = a.demux(split, errW)
		}
		if !split.done {
			split.done = true
			close(split.pid)
		}
		_ = outW.Close()
		_ = errW.Close()
		close(ended)
	}()
	go p.stdout.drain(p.stdoutSource(outR))
	go p.stderr.drain(errR)
	var pid int
	select {
	case got, ok := <-split.pid:
		if ok {
			pid = got
		}
	case <-cctx.Done():
	}
	if pid == 0 {
		if p.tty != nil {
			p.tty.close()
		}
		_ = a.conn.Close()
		<-ended
		<-p.stderr.done
		said, _, _ := p.stderr.snapshot()
		if r.tty != nil {
			<-p.stdout.done
			said, _, _ = p.stdout.snapshot()
		}
		msg := strings.Join(strings.Fields(strings.ToValidUTF8(string(said), "?")), " ")
		if len(msg) > 300 {
			msg = msg[:300] + "..."
		}
		if msg == "" {
			msg = "no message"
		}
		return nil, fmt.Errorf("%s in %s didn't start the program (%s); the driver needs %s in the container, a POSIX shell, to start a command", containerShell, t.describe(), msg, containerShell)
	}
	p.pid, p.group, ops.group = pid, pid, pid
	t.keeperAdd(pid)
	go p.waitExec(t, execID, ended)
	p.feed(r)
	if r.limit > 0 {
		go p.deadline(r.limit, r.grace)
	}
	return p, nil
}

func (p *process) waitExec(t *containerTarget, execID string, ended <-chan struct{}) {
	tick := time.NewTicker(statePoll)
	defer tick.Stop()
	for {
		ctx, cancel := context.WithTimeout(context.Background(), apiTimeout)
		st, err := t.api.state(ctx, execID)
		cancel()
		switch {
		case err == nil && !st.Running && st.ExitCode != nil:
			p.exit(*st.ExitCode, "", nil)
			return
		case errors.Is(err, errNoContainer):
			p.exit(-1, "", nil)
			return
		}
		select {
		case <-tick.C:
		case <-ended:
			ended = nil
		}
	}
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
		p.mu.Lock()
		p.timedOut, p.killed = true, true
		p.mu.Unlock()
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
		stdout:      stdout,
		stderr:      stderr,
		stdoutTotal: stdoutTotal,
		stderrTotal: stderrTotal,
	}, nil
}

type containerKeeper struct {
	cmd *exec.Cmd
	w   io.WriteCloser
}

func (t *containerTarget) ensureKeeper() error {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.keeper != nil {
		return nil
	}
	self, err := os.Executable()
	if err != nil {
		return err
	}
	cmd := exec.Command(self, containerKeeperArg, t.socket, t.info.ID)
	cmd.Dir = "/"
	cmd.Env = []string{}
	ownSession(cmd)
	w, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	t.keeper = &containerKeeper{cmd: cmd, w: w}
	go func() { _ = cmd.Wait() }()
	return nil
}

func (t *containerTarget) keeperAdd(group int) {
	t.keeperLine("+" + strconv.Itoa(group))
}

func (t *containerTarget) keeperDone(group int) {
	t.keeperLine("-" + strconv.Itoa(group))
}

func (t *containerTarget) keeperLine(line string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.keeper != nil {
		_, _ = io.WriteString(t.keeper.w, line+"\n")
	}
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
		_ = t.kill(ctx, group, "KILL", true)
		cancel()
	}
	return 0
}
