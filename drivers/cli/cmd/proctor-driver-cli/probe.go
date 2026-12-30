package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/bezmoradi/proctor/protocol/duration"
)

const (
	probeArg     = "-network-probe"
	probeTimeout = 10 * time.Second
	probeDial    = 2 * time.Second
	probeReached = 3
)

func probeNetwork(ctx context.Context) error {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return fmt.Errorf("the driver can't open a listener on 127.0.0.1 to check the restriction against: %v", err)
	}
	defer func() { _ = ln.Close() }()
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			_ = c.Close()
		}
	}()
	addr := ln.Addr().String()
	c, err := net.DialTimeout("tcp", addr, probeDial)
	if err != nil {
		return fmt.Errorf("the driver can't reach its own listener on %s, so a refused connection would prove nothing: %v", addr, err)
	}
	_ = c.Close()
	exe, err := os.Executable()
	if err != nil {
		return fmt.Errorf("the driver can't find its own program to start the probe: %v", err)
	}
	pctx, cancel := context.WithTimeout(ctx, probeTimeout)
	defer cancel()
	cmd := exec.CommandContext(pctx, exe, probeArg, addr)
	cmd.Env = []string{}
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	ownGroup(cmd)
	if err := cutNetwork(cmd); err != nil {
		return err
	}
	err = cmd.Run()
	var exit *exec.ExitError
	switch {
	case err == nil:
		return nil
	case pctx.Err() != nil:
		return fmt.Errorf("the probe started without network didn't end by the step's deadline, or within %s", duration.Format(probeTimeout))
	case errors.As(err, &exit) && exit.ExitCode() == probeReached:
		return fmt.Errorf("a probe started without network connected to %s, where the driver listens, anyway", addr)
	case errors.As(err, &exit):
		return fmt.Errorf("the probe started without network failed: %v: %s", err, strings.TrimSpace(out.String()))
	}
	return fmt.Errorf("a program can't be started without network: %v; %s", err, networkHint)
}

func probeChild(addr string) int {
	c, err := net.DialTimeout("tcp", addr, probeDial)
	if err == nil {
		_ = c.Close()
		return probeReached
	}
	return 0
}
