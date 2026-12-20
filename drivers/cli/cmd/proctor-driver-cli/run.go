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
)

const (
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
	defer close(c.done)
	b := make([]byte, 32<<10)
	for {
		n, err := r.Read(b)
		if n > 0 {
			c.mu.Lock()
			c.total += int64(n)
			if room := streamLimit - len(c.buf); room > 0 {
				c.buf = append(c.buf, b[:min(n, room)]...)
				c.arrived()
			}
			c.notify()
			c.mu.Unlock()
		}
		if err != nil {
			return
		}
	}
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

func execute(ctx context.Context, r run) (outcome, error) {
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
	start := time.Now()
	if err := cmd.Start(); err != nil {
		closeAll()
		return outcome{}, err
	}
	_ = outW.Close()
	_ = errW.Close()
	_ = inR.Close()
	go func() {
		_, _ = io.WriteString(inW, r.stdin)
		_ = inW.Close()
	}()
	stdout, stderr := newCapture(), newCapture()
	go stdout.drain(outR)
	go stderr.drain(errR)
	waited := make(chan struct{})
	go func() {
		_ = cmd.Wait()
		close(waited)
	}()
	var termGrace time.Duration
	if canStop {
		termGrace = min(r.grace, max(r.limit, 0)/2)
	}
	timer := time.NewTimer(max(r.limit-termGrace, 0))
	defer timer.Stop()
	timedOut, termed, killed := false, false, false
	select {
	case <-waited:
	case <-timer.C:
		timedOut = true
		if termGrace > 0 {
			termed = true
			stopGroup(cmd)
			killed = !stopped(ctx, cmd, waited, termGrace)
		} else {
			killed = true
		}
	case <-ctx.Done():
		timedOut, killed = true, true
	}
	killGroup(cmd)
	<-waited
	duration := time.Since(start)
	grace := time.NewTimer(drainGrace)
	defer grace.Stop()
	for _, c := range []*capture{stdout, stderr} {
		select {
		case <-c.done:
		case <-grace.C:
			_ = outR.Close()
			_ = errR.Close()
			<-c.done
		}
	}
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
		usage:       used,
	}, nil
}

func stopped(ctx context.Context, cmd *exec.Cmd, waited <-chan struct{}, grace time.Duration) bool {
	hard := time.NewTimer(grace)
	defer hard.Stop()
	select {
	case <-waited:
	case <-hard.C:
		return false
	case <-ctx.Done():
		return false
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
