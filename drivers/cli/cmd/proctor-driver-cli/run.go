package main

import (
	"context"
	"io"
	"os"
	"os/exec"
	"regexp"
	"slices"
	"sort"
	"sync"
	"time"

	"github.com/bezmoradi/proctor/protocol"
)

const (
	noKeeper   = "the driver can't start the keeper that stops what a command started if the driver ends"
	keeperLost = "the driver couldn't tell its keeper which process group to stop if the driver ends, so it killed the program"

	drainGrace  = 200 * time.Millisecond
	groupPoll   = 20 * time.Millisecond
	arrivalSlot = time.Millisecond
	maxArrivals = 1 << 14
)

type run struct {
	tty        *ttySpec
	wrapped    bool
	path       string
	argv       []string
	dir        string
	env        []string
	stdin      string
	limit      time.Duration
	grace      time.Duration
	offline    bool
	closeStdin bool
	closeOut   []string
	answers    []answerRule
	then       string
	entry      *entry
}

type outcome struct {
	exitCode    int
	signal      string
	duration    time.Duration
	before      time.Duration
	after       time.Duration
	timedOut    bool
	termed      bool
	killed      bool
	grace       time.Duration
	stdout      []byte
	stderr      []byte
	stdoutTotal int64
	stderrTotal int64
	late        bool
	left        bool
	usage       *usage
}

type usage struct {
	user      time.Duration
	system    time.Duration
	maxRSSKiB int64
}

func (u *usage) add(fact map[string]any) {
	if u == nil {
		return
	}
	fact["cpu_user_ms"] = u.user.Milliseconds()
	fact["cpu_system_ms"] = u.system.Milliseconds()
	fact["max_rss_kib"] = u.maxRSSKiB
}

type capture struct {
	mu       sync.Mutex
	buf      []byte
	total    int64
	done     chan struct{}
	grew     chan struct{}
	base     time.Time
	arrivals []arrival
}

type arrival struct {
	end int
	at  time.Duration
}

func newCapture() *capture {
	return &capture{done: make(chan struct{})}
}

func newTimedCapture() *capture {
	return &capture{done: make(chan struct{}), grew: make(chan struct{}), base: time.Now()}
}

func (c *capture) drain(r io.Reader) {
	c.gather(c, r)
}

func (c *capture) gather(w io.Writer, r io.Reader) {
	defer close(c.done)
	_, _ = io.Copy(w, r)
}

func (c *capture) Write(b []byte) (int, error) {
	if len(b) == 0 {
		return 0, nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.total += int64(len(b))
	if room := streamLimit - len(c.buf); room > 0 {
		c.buf = append(c.buf, b[:min(len(b), room)]...)
		c.arrived()
	}
	c.notify()
	return len(b), nil
}

func (c *capture) arrived() {
	if c.grew == nil {
		return
	}
	at := time.Since(c.base)
	switch last := len(c.arrivals) - 1; {
	case last >= 0 && at-c.arrivals[last].at < arrivalSlot:
		c.arrivals[last].end = len(c.buf)
	default:
		if len(c.arrivals) == maxArrivals {
			for i := range maxArrivals / 2 {
				c.arrivals[i] = arrival{end: c.arrivals[2*i+1].end, at: c.arrivals[2*i].at}
			}
			c.arrivals = c.arrivals[:maxArrivals/2]
		}
		c.arrivals = append(c.arrivals, arrival{end: len(c.buf), at: at})
	}
}

func (c *capture) notify() {
	if c.grew == nil {
		return
	}
	close(c.grew)
	c.grew = make(chan struct{})
}

func (c *capture) view() ([]byte, int64, <-chan struct{}) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return slices.Clip(c.buf), c.total, c.grew
}

func (c *capture) arrivalOf(re *regexp.Regexp, buf []byte) time.Time {
	c.mu.Lock()
	marks := append([]arrival(nil), c.arrivals...)
	c.mu.Unlock()
	if k := sort.Search(len(marks), func(i int) bool { return marks[i].end >= len(buf) }); k < len(marks) {
		marks = marks[:k+1]
		marks[k].end = len(buf)
	}
	i := sort.Search(len(marks), func(i int) bool { return re.Match(buf[:marks[i].end]) })
	if i == len(marks) {
		i = len(marks) - 1
	}
	return c.base.Add(marks[i].at)
}

func (c *capture) snapshot() ([]byte, int64, bool) {
	done := false
	select {
	case <-c.done:
		done = true
	default:
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]byte(nil), c.buf...), c.total, done
}

func (r run) closeReaders(outR, errR *os.File) {
	for name, f := range map[string]*os.File{streamStdout: outR, streamStderr: errR} {
		if slices.Contains(r.closeOut, name) {
			_ = f.Close()
		}
	}
}

func execute(ctx context.Context, r run, k *keeper) (outcome, error) {
	var opened []*os.File
	closeAll := func() {
		for _, f := range opened {
			_ = f.Close()
		}
	}
	pipe := func() (*os.File, *os.File, error) {
		rd, wr, err := os.Pipe()
		if err == nil {
			opened = append(opened, rd, wr)
		}
		return rd, wr, err
	}
	outR, outW, err := pipe()
	if err != nil {
		return outcome{}, err
	}
	errR, errW, err := pipe()
	if err != nil {
		closeAll()
		return outcome{}, err
	}
	inR, inW, err := pipe()
	if err != nil {
		closeAll()
		return outcome{}, err
	}
	cmd := &exec.Cmd{Path: r.path, Args: r.argv, Dir: r.dir, Env: r.env, Stdin: inR, Stdout: outW, Stderr: errW}
	r.closeReaders(outR, errR)
	ownGroup(cmd)
	if r.offline {
		if err := cutNetwork(cmd); err != nil {
			closeAll()
			return outcome{}, err
		}
	}
	if canStop {
		if err := k.start(); err != nil {
			closeAll()
			return outcome{}, protocol.Errorf(protocol.CauseDriverFailed, "%s: %v", noKeeper, err)
		}
	}
	if r.stdin == "" {
		_ = inW.Close()
	}
	start := time.Now()
	if err := cmd.Start(); err != nil {
		closeAll()
		return outcome{}, err
	}
	if err := k.add(cmd.Process.Pid); err != nil {
		killGroup(cmd)
		_ = cmd.Wait()
		closeAll()
		return outcome{}, protocol.Errorf(protocol.CauseDriverFailed, "%s: %v", keeperLost, err)
	}
	defer k.done(cmd.Process.Pid)
	_ = outW.Close()
	_ = errW.Close()
	_ = inR.Close()
	if r.stdin != "" {
		go func() {
			_, _ = io.WriteString(inW, r.stdin)
			_ = inW.Close()
		}()
	}
	stdout, stderr := newCapture(), newCapture()
	outEnd, errEnd := newOutputEnd(outR), newOutputEnd(errR)
	go stdout.drain(outEnd)
	go stderr.drain(errEnd)
	waited := make(chan struct{})
	go func() {
		_ = cmd.Wait()
		close(waited)
	}()
	var termGrace time.Duration
	if canStop {
		termGrace = min(r.grace, max(r.limit, 0))
	}
	timer := time.NewTimer(max(r.limit-termGrace, 0))
	defer timer.Stop()
	timedOut, termed, killed := false, false, false
	select {
	case <-waited:
	case <-timer.C:
		if closed(waited) {
			break
		}
		timedOut = true
		if termGrace > 0 {
			termed = true
			stopGroup(cmd)
			killed = !stopped(ctx, cmd, waited, termGrace)
		} else {
			killed = true
		}
	case <-ctx.Done():
		if !closed(waited) {
			timedOut, killed = true, true
		}
	}
	killGroup(cmd)
	<-waited
	duration := time.Since(start)
	settle(outEnd, errEnd)
	left := !closedWithin(drainGrace, stdout, stderr)
	_ = inW.Close()
	_ = outR.Close()
	_ = errR.Close()
	<-stdout.done
	<-stderr.done
	var used *usage
	if !r.wrapped {
		used = resourceUsage(cmd.ProcessState)
	}
	return outcome{
		exitCode:    cmd.ProcessState.ExitCode(),
		signal:      exitSignal(cmd.ProcessState),
		duration:    duration,
		timedOut:    timedOut,
		termed:      termed,
		killed:      killed,
		grace:       termGrace,
		stdout:      stdout.buf,
		stderr:      stderr.buf,
		stdoutTotal: stdout.total,
		stderrTotal: stderr.total,
		left:        left,
		usage:       used,
	}, nil
}

func closed(c <-chan struct{}) bool {
	select {
	case <-c:
		return true
	default:
		return false
	}
}

func (c *capture) ended() bool { return closed(c.done) }

func closedWithin(limit time.Duration, streams ...*capture) bool {
	t := time.NewTimer(limit)
	defer t.Stop()
	for i, c := range streams {
		select {
		case <-c.done:
		case <-t.C:
			return !slices.ContainsFunc(streams[i:], func(c *capture) bool { return !c.ended() })
		}
	}
	return true
}

func stopped(ctx context.Context, cmd *exec.Cmd, waited <-chan struct{}, grace time.Duration) bool {
	hard := time.NewTimer(grace)
	defer hard.Stop()
	select {
	case <-waited:
	case <-hard.C:
		return closed(waited) && !groupRunning(cmd)
	case <-ctx.Done():
		return closed(waited) && !groupRunning(cmd)
	}
	poll := time.NewTicker(groupPoll)
	defer poll.Stop()
	for groupRunning(cmd) {
		select {
		case <-poll.C:
		case <-hard.C:
			return !groupRunning(cmd)
		case <-ctx.Done():
			return false
		}
	}
	return true
}
