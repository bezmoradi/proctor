//go:build unix

package main

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"strconv"
	"syscall"
	"time"
)

const (
	keeperArg  = "-process-keeper"
	zombieWait = 2 * time.Second
	zombiePoll = 20 * time.Millisecond
)

var signals = map[string]syscall.Signal{
	"TERM": syscall.SIGTERM,
	"INT":  syscall.SIGINT,
	"HUP":  syscall.SIGHUP,
	"QUIT": syscall.SIGQUIT,
	"KILL": syscall.SIGKILL,
	"USR1": syscall.SIGUSR1,
	"USR2": syscall.SIGUSR2,
	"ABRT": syscall.SIGABRT,
	"ALRM": syscall.SIGALRM,
	"BUS":  syscall.SIGBUS,
	"FPE":  syscall.SIGFPE,
	"ILL":  syscall.SIGILL,
	"PIPE": syscall.SIGPIPE,
	"SEGV": syscall.SIGSEGV,
	"TRAP": syscall.SIGTRAP,
}

func startKeeper() (*exec.Cmd, *os.File, int, error) {
	exe, err := os.Executable()
	if err != nil {
		return nil, nil, 0, fmt.Errorf("the driver can't find its own program: %v", err)
	}
	rd, wr, err := os.Pipe()
	if err != nil {
		return nil, nil, 0, err
	}
	cmd := &exec.Cmd{Path: exe, Args: []string{exe, keeperArg}, Dir: "/", Env: []string{}, Stdin: rd}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	err = cmd.Start()
	_ = rd.Close()
	if err != nil {
		_ = wr.Close()
		return nil, nil, 0, err
	}
	return cmd, wr, cmd.Process.Pid, nil
}

func keeperChild() int {
	signal.Ignore(syscall.SIGTERM, syscall.SIGINT, syscall.SIGHUP, syscall.SIGQUIT, syscall.SIGUSR1, syscall.SIGUSR2, syscall.SIGPIPE)
	sessions := map[int]bool{}
	sc := bufio.NewScanner(os.Stdin)
	for sc.Scan() {
		line := sc.Text()
		if len(line) < 2 {
			continue
		}
		n, err := strconv.Atoi(line[1:])
		if err != nil || n < 2 {
			continue
		}
		sessions[n] = line[0] == '+'
	}
	for group, live := range sessions {
		if live {
			_ = syscall.Kill(-group, syscall.SIGKILL)
		}
	}
	_ = syscall.Kill(0, syscall.SIGKILL)
	return 0
}

func joinGroup(cmd *exec.Cmd, group int) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true, Pgid: group}
}

func signalGroup(group int, name string) error {
	sig, ok := signals[name]
	if !ok {
		return fmt.Errorf("unknown signal %s", name)
	}
	reaped := time.Now().Add(zombieWait)
	for {
		err := syscall.Kill(-group, sig)
		switch {
		case err == nil, errors.Is(err, syscall.ESRCH):
			return nil
		case errors.Is(err, syscall.EPERM) && time.Now().Before(reaped):
			time.Sleep(zombiePoll)
		case errors.Is(err, syscall.EPERM):
			return fmt.Errorf("%w: for %s, the group held no process the driver may signal, only ones of another user or ones that exited and no parent reaped", err, zombieWait)
		default:
			return err
		}
	}
}

func exitSignal(ps *os.ProcessState) string {
	ws, ok := ps.Sys().(syscall.WaitStatus)
	if !ok || !ws.Signaled() {
		return ""
	}
	sig := ws.Signal()
	for name, s := range signals {
		if s == sig {
			return name
		}
	}
	return strconv.Itoa(int(sig))
}

func ignoreStops() {
	signal.Ignore(syscall.SIGTERM, syscall.SIGINT, syscall.SIGHUP, syscall.SIGQUIT, syscall.SIGPIPE)
}
