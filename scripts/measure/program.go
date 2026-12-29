package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"
)

const (
	stackEnd     = time.Second
	politeEnd    = 5 * time.Second
	cleaningUp   = 15 * time.Minute
	secondsInDay = 24 * 60 * 60
)

type program struct {
	args    []string
	dir     string
	env     []string
	out     string
	err     string
	limit   time.Duration
	patient bool
	watch   func(ctx context.Context, pid int)
}

type ended struct {
	code      int
	found     bool
	signal    syscall.Signal
	overLimit bool
	wall      time.Duration
	processor time.Duration
	peak      float64
}

func (e ended) String() string {
	switch {
	case e.overLimit:
		return "stopped at the limit"
	case e.signal != 0:
		return "ended by " + e.signal.String()
	}
	return "exit " + strconv.Itoa(e.code)
}

func (p program) run(ctx context.Context) (e ended, err error) {
	if err := ctx.Err(); err != nil {
		return ended{}, err
	}
	cmd := exec.Command(p.args[0], p.args[1:]...)
	cmd.Dir = p.dir
	cmd.Env = append(os.Environ(), p.env...)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	stdout, err := os.Create(p.out)
	if err != nil {
		return ended{}, err
	}
	defer func() { err = errors.Join(err, stdout.Close()) }()
	stderr, err := os.Create(p.err)
	if err != nil {
		return ended{}, err
	}
	defer func() { err = errors.Join(err, stderr.Close()) }()
	cmd.Stdout, cmd.Stderr = stdout, stderr
	began := time.Now()
	if err := cmd.Start(); err != nil {
		return ended{}, err
	}
	watching, stopWatching := context.WithCancel(ctx)
	watched := make(chan struct{})
	go func() {
		defer close(watched)
		if p.watch != nil {
			p.watch(watching, cmd.Process.Pid)
		}
	}()
	waited := make(chan error, 1)
	go func() { waited <- cmd.Wait() }()
	var limit <-chan time.Time
	if p.limit > 0 {
		timer := time.NewTimer(p.limit)
		defer timer.Stop()
		limit = timer.C
	}
	var over bool
	var wall time.Duration
	select {
	case err = <-waited:
		wall = time.Since(began)
	case <-ctx.Done():
		err = end(cmd.Process.Pid, waited, p.longestEnd(0))
	case <-limit:
		over, wall = true, time.Since(began)
		if !p.patient {
			signalOne(cmd.Process.Pid, syscall.SIGQUIT)
			pause(ctx, stackEnd)
		}
		err = end(cmd.Process.Pid, waited, p.longestEnd(cleaningUp))
	}
	stopWatching()
	<-watched
	if stopped := ctx.Err(); stopped != nil {
		return ended{}, stopped
	}
	if _, isExit := errors.AsType[*exec.ExitError](err); err != nil && !isExit {
		return ended{}, err
	}
	state := cmd.ProcessState
	status, err := statusOf(state)
	if err != nil {
		return ended{}, err
	}
	peak, err := peakBytes(state)
	if err != nil {
		return ended{}, err
	}
	e = ended{code: status.ExitStatus(), overLimit: over, wall: wall, processor: state.UserTime() + state.SystemTime(), peak: peak}
	if status.Signaled() {
		e.signal = status.Signal()
	}
	return e, nil
}

func (p program) longestEnd(patient time.Duration) time.Duration {
	if p.patient {
		return patient
	}
	return politeEnd
}

func end(pid int, waited <-chan error, longest time.Duration) error {
	below := descendants(pid)
	signalGroup(pid, syscall.SIGTERM)
	var err error
	for began := time.Now(); waited != nil || groupRuns(pid); {
		if longest > 0 && time.Since(began) > longest {
			signalGroup(pid, syscall.SIGQUIT)
			time.Sleep(stackEnd)
			signalGroup(pid, syscall.SIGKILL)
			longest = 0
		}
		select {
		case err = <-waited:
			waited = nil
		case <-time.After(betweenLooks):
		}
	}
	running := map[int]string{}
	for _, p := range listed(processes()) {
		running[p.pid] = p.command
	}
	for _, p := range below {
		if running[p.pid] == p.command {
			signalOne(p.pid, syscall.SIGKILL)
		}
	}
	return err
}

func groupRuns(pid int) bool { return syscall.Kill(-pid, 0) == nil }

func signalGroup(pid int, s syscall.Signal) { signalOne(-pid, s) }

func signalOne(pid int, s syscall.Signal) {
	if err := syscall.Kill(pid, s); err != nil && !errors.Is(err, syscall.ESRCH) && !errors.Is(err, syscall.EPERM) {
		fmt.Fprintf(os.Stderr, "measure: can't end process %d: %v\n", pid, err)
	}
}

func statusOf(state *os.ProcessState) (syscall.WaitStatus, error) {
	status, ok := state.Sys().(syscall.WaitStatus)
	if !ok {
		return status, fmt.Errorf("this system doesn't say how a program ended: %v", state)
	}
	return status, nil
}

func peakBytes(state *os.ProcessState) (float64, error) {
	used, ok := state.SysUsage().(*syscall.Rusage)
	if !ok {
		return 0, fmt.Errorf("this system doesn't say what a program used: %v", state)
	}
	peak := float64(used.Maxrss)
	if runtime.GOOS != "darwin" {
		peak *= 1024
	}
	return peak, nil
}

type process struct {
	pid, parent int
	processor   time.Duration
	line        string
	command     string
}

func listed(all []process, err error) []process {
	if err != nil {
		fmt.Fprintf(os.Stderr, "measure: %v\n", err)
	}
	return all
}

func processes() ([]process, error) {
	out, err := output(context.Background(), ".", "ps", "-A", "-o", "pid=,ppid=,time=,stat=,command=")
	if err != nil {
		return nil, err
	}
	var all []process
	var unread error
	for line := range strings.Lines(out) {
		fields := strings.Fields(line)
		if len(fields) < 5 {
			continue
		}
		pid, pidErr := strconv.Atoi(fields[0])
		parent, parentErr := strconv.Atoi(fields[1])
		used, timeErr := processorTime(fields[2])
		if errors.Join(pidErr, parentErr, timeErr) != nil {
			unread = fmt.Errorf("ps printed a line that can't be read: %q", line)
			continue
		}
		all = append(all, process{pid: pid, parent: parent, processor: used, line: strings.TrimSpace(line), command: strings.Join(fields[4:], " ")})
	}
	return all, unread
}

func processorTime(text string) (time.Duration, error) {
	days, clock, found := strings.Cut(text, "-")
	if !found {
		days, clock = "0", text
	}
	total, err := strconv.ParseFloat(days, 64)
	if err != nil {
		return 0, err
	}
	parts := strings.Split(clock, ":")
	total *= secondsInDay
	unit := 1.0
	for _, part := range slices.Backward(parts) {
		n, err := strconv.ParseFloat(part, 64)
		if err != nil {
			return 0, err
		}
		total += n * unit
		unit *= 60
	}
	return time.Duration(total * float64(time.Second)), nil
}

func descendants(pid int) []process {
	children := map[int][]process{}
	for _, p := range listed(processes()) {
		children[p.parent] = append(children[p.parent], p)
	}
	found := append([]process{}, children[pid]...)
	for i := 0; i < len(found); i++ {
		found = append(found, children[found[i].pid]...)
	}
	return found
}
