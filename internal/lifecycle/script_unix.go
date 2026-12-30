//go:build unix

package lifecycle

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"proctor/internal/runlog"
	"proctor/internal/toolpath"
)

const (
	killGrace = 5 * time.Second
	exitGrace = time.Second
)

func Supported() error { return nil }

type Group struct {
	pgid   int
	holder *exec.Cmd
	hold   *os.File
	dead   bool
}

func HoldGroup() (*Group, error) {
	r, w, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	cmd := exec.Command("/bin/sh", "-c", "trap '' TERM; read -r _ || :")
	cmd.Stdin, cmd.Env = r, []string{"PATH=/usr/bin:/bin"}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	err = cmd.Start()
	r.Close()
	if err != nil {
		w.Close()
		return nil, fmt.Errorf("cannot start the process that holds the scripts' process group: %w", err)
	}
	return &Group{pgid: cmd.Process.Pid, holder: cmd, hold: w}, nil
}

func (g *Group) Run(ctx context.Context, path, workDir string, args, env []string, limit Limit, out *os.File) Script {
	if g == nil || g.dead {
		return RunScript(ctx, path, workDir, args, env, limit, out)
	}
	return run(ctx, g, path, workDir, args, env, limit, out)
}

func (g *Group) Stop() ([]string, error) {
	if g == nil {
		return nil, nil
	}
	defer g.release()
	if g.dead {
		return nil, nil
	}
	left, err := g.members()
	for settled := time.Now().Add(exitGrace); err == nil && len(left) > 0 && time.Now().Before(settled); left, err = g.members() {
		time.Sleep(100 * time.Millisecond)
	}
	if err == nil && len(left) == 0 {
		return nil, nil
	}
	_ = syscall.Kill(-g.pgid, syscall.SIGTERM)
	deadline := time.Now().Add(killGrace)
	if err != nil {
		deadline = time.Now().Add(time.Second)
	}
	for time.Now().Before(deadline) {
		if m, merr := g.members(); merr == nil && len(m) == 0 {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	_ = syscall.Kill(-g.pgid, syscall.SIGKILL)
	g.dead = true
	return left, err
}

func (g *Group) Leave() []string {
	if g == nil {
		return nil
	}
	defer g.release()
	if g.dead {
		return nil
	}
	left, _ := g.members()
	g.dead = true
	return left
}

func (g *Group) release() {
	g.hold.Close()
	_ = g.holder.Wait()
}

func (g *Group) members() ([]string, error) {
	ps, err := toolpath.Look("ps")
	if err != nil {
		return nil, fmt.Errorf("cannot list the process group: %w", err)
	}
	b, err := exec.Command(ps, "-A", "-o", "pid=", "-o", "pgid=", "-o", "stat=", "-o", "comm=").Output()
	if err != nil {
		return nil, fmt.Errorf("cannot list the process group: %w", err)
	}
	var left []string
	sc := bufio.NewScanner(bytes.NewReader(b))
	for sc.Scan() {
		f := strings.Fields(sc.Text())
		if len(f) < 4 || strings.HasPrefix(f[2], "Z") {
			continue
		}
		pid, err1 := strconv.Atoi(f[0])
		pgid, err2 := strconv.Atoi(f[1])
		if err1 != nil || err2 != nil || pgid != g.pgid || pid == g.pgid {
			continue
		}
		left = append(left, filepath.Base(strings.Join(f[3:], " "))+" (pid "+f[0]+")")
	}
	return left, nil
}

func RunScript(ctx context.Context, path, workDir string, args, env []string, limit Limit, out *os.File) Script {
	return run(ctx, nil, path, workDir, args, env, limit, out)
}

func RunCommand(ctx context.Context, cmd *exec.Cmd, limit Limit) Script {
	s := supervise(ctx, nil, cmd, limit)
	logCommand(ctx, cmd, s)
	if cmd.Process != nil {
		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	}
	return s
}

func run(ctx context.Context, g *Group, path, workDir string, args, env []string, limit Limit, out *os.File) Script {
	cmd := exec.Command(path, args...)
	cmd.Dir, cmd.Env = workDir, env
	cmd.Stdout, cmd.Stderr = out, out
	runlog.From(ctx).Info("script started", "script", path)
	s := supervise(ctx, g, cmd, limit)
	logScript(ctx, s, env, out.Name())
	return s
}

func supervise(ctx context.Context, g *Group, cmd *exec.Cmd, limit Limit) Script {
	began := time.Now()
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if g != nil {
		cmd.SysProcAttr.Pgid = g.pgid
	}
	s := Script{Path: cmd.Args[0], limit: limit}
	if err := cmd.Start(); err != nil {
		s.ExitCode, s.Error = -1, err.Error()
		s.DurationMS = time.Since(began).Milliseconds()
		return s
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	watched, unwatch := context.WithCancel(ctx)
	defer unwatch()
	type reach struct {
		after string
		err   error
	}
	reached := make(chan reach, 1)
	go func() {
		if after, err := limit.Reached(watched, cmd.Process.Pid); after != "" || err != nil {
			reached <- reach{after, err}
		}
	}()
	stop := func() error {
		if g == nil {
			return killGroup(cmd.Process.Pid, done)
		}
		g.dead = true
		return killGroup(g.pgid, done)
	}
	var err error
	ended := func() bool {
		select {
		case err = <-done:
			return true
		default:
			return false
		}
	}
	select {
	case err = <-done:
	case r := <-reached:
		if ended() {
			break
		}
		err = stop()
		if r.err != nil {
			s.Error = r.err.Error() + "; its process group was killed"
			break
		}
		s.TimedOut, s.After = true, r.after
		s.Error = "timed out after " + r.after + "; its process group was killed"
	case <-ctx.Done():
		if ended() {
			break
		}
		s.Stopped = true
		err = stop()
		s.Error = "interrupted; its process group was killed"
	}
	s.DurationMS = time.Since(began).Milliseconds()
	var exit *exec.ExitError
	switch {
	case err == nil:
		s.ExitCode = 0
	case errors.As(err, &exit):
		s.ExitCode = exit.ExitCode()
	default:
		s.ExitCode = -1
	}
	if s.Error == "" && err != nil {
		s.Error = err.Error()
	}
	return s
}

func killGroup(pid int, done chan error) error {
	_ = syscall.Kill(-pid, syscall.SIGTERM)
	select {
	case err := <-done:
		_ = syscall.Kill(-pid, syscall.SIGKILL)
		return err
	case <-time.After(killGrace):
	}
	_ = syscall.Kill(-pid, syscall.SIGKILL)
	return <-done
}
