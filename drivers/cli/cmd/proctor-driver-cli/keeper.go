package main

import (
	"fmt"
	"io"
	"os"
	"os/exec"
	"sync"
)

type keeper struct {
	args []string

	mu       sync.Mutex
	in       io.WriteCloser
	groups   map[int]bool
	replaced bool
}

func (k *keeper) start() error {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.replaced = false
	if k.in != nil {
		return nil
	}
	return k.launch()
}

func (k *keeper) launch() error {
	self, err := os.Executable()
	if err != nil {
		return fmt.Errorf("the driver can't find its own program: %v", err)
	}
	cmd := exec.Command(self, k.args...)
	cmd.Dir = "/"
	cmd.Env = []string{}
	ownSession(cmd)
	in, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	go func() {
		_ = cmd.Wait()
		k.replace(in)
	}()
	for group := range k.groups {
		if err := tell(in, '+', group); err != nil {
			_ = in.Close()
			return err
		}
	}
	k.in = in
	return nil
}

func (k *keeper) replace(lost io.WriteCloser) {
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.in != lost {
		return
	}
	k.in = nil
	if k.replaced || len(k.groups) == 0 {
		return
	}
	k.replaced = true
	if err := k.launch(); err != nil {
		fmt.Fprintf(os.Stderr, "cli driver: its keeper ended, and it can't start another: %v\n", err)
	}
}

func (k *keeper) add(group int) error {
	if !canStop {
		return nil
	}
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.groups == nil {
		k.groups = map[int]bool{}
	}
	k.groups[group] = true
	if k.in != nil && tell(k.in, '+', group) == nil {
		return nil
	}
	if err := k.launch(); err != nil {
		delete(k.groups, group)
		return err
	}
	return nil
}

func (k *keeper) done(group int) {
	k.mu.Lock()
	defer k.mu.Unlock()
	delete(k.groups, group)
	if k.in != nil {
		_ = tell(k.in, '-', group)
	}
}

func tell(in io.Writer, sign rune, group int) error {
	_, err := fmt.Fprintf(in, "%c%d\n", sign, group)
	return err
}
