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

	mu sync.Mutex
	in io.WriteCloser
}

func (k *keeper) start() error {
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.in != nil {
		return nil
	}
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
	k.in = in
	go func() { _ = cmd.Wait() }()
	return nil
}

func (k *keeper) add(group int) error {
	return k.tell('+', group)
}

func (k *keeper) done(group int) {
	_ = k.tell('-', group)
}

func (k *keeper) tell(sign rune, group int) error {
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.in == nil {
		return nil
	}
	_, err := fmt.Fprintf(k.in, "%c%d\n", sign, group)
	if err != nil {
		_ = k.in.Close()
		k.in = nil
	}
	return err
}
