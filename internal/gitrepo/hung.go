package gitrepo

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"sync"
	"sync/atomic"
	"time"
)

const hungAfter = 10 * time.Second

type interrupt struct {
	ctx     context.Context
	hung    atomic.Pointer[hungError]
	mu      sync.Mutex
	settled bool
	running sync.WaitGroup
}

var errSettled = errors.New("no git is started after the interrupt")

type hungError struct{ command string }

func (e *hungError) Error() string {
	return fmt.Sprintf("git %s hadn't ended %s after the interrupt, so Proctor stopped it", e.command, hungAfter)
}

func Stopped(err error) bool {
	_, hung := errors.AsType[*hungError](err)
	return hung
}

func (r *Repo) Hung() error {
	if r == nil {
		return nil
	}
	return r.until.stopped()
}

func (r *Repo) Settle() error {
	if r == nil {
		return nil
	}
	r.until.mu.Lock()
	r.until.settled = true
	r.until.mu.Unlock()
	r.until.running.Wait()
	return r.until.stopped()
}

func (i *interrupt) begin() error {
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.settled {
		return errSettled
	}
	i.running.Add(1)
	return nil
}

func (i *interrupt) stopped() error {
	if hung := i.hung.Load(); hung != nil {
		return hung
	}
	return nil
}

func (i *interrupt) watch(git *os.Process, command string) (killed <-chan struct{}, ended func()) {
	var mu sync.Mutex
	var timer *time.Timer
	over, dead := false, make(chan struct{})
	stop := func() {
		mu.Lock()
		defer mu.Unlock()
		if over {
			return
		}
		if err := git.Kill(); err == nil || errors.Is(err, os.ErrProcessDone) {
			i.hung.CompareAndSwap(nil, &hungError{command})
			close(dead)
		}
	}
	forget := context.AfterFunc(i.ctx, func() {
		mu.Lock()
		defer mu.Unlock()
		if !over {
			timer = time.AfterFunc(hungAfter, stop)
		}
	})
	return dead, func() {
		forget()
		mu.Lock()
		defer mu.Unlock()
		over = true
		if timer != nil {
			timer.Stop()
		}
	}
}

func (i *interrupt) wait(cmd *exec.Cmd, command string) error {
	killed, ended := i.watch(cmd.Process, command)
	waited := make(chan error, 1)
	go func() { waited <- cmd.Wait() }()
	select {
	case err := <-waited:
		ended()
		if hung := i.stopped(); err != nil && hung != nil {
			return hung
		}
		return err
	case <-killed:
		ended()
		return i.stopped()
	}
}

func (i *interrupt) run(cmd *exec.Cmd, command string) error {
	if err := i.stopped(); err != nil {
		return err
	}
	if err := i.begin(); err != nil {
		return err
	}
	defer i.running.Done()
	if err := cmd.Start(); err != nil {
		return err
	}
	return i.wait(cmd, command)
}
