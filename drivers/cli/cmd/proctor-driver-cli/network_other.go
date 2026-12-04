//go:build !darwin && !linux

package main

import (
	"fmt"
	"os/exec"
	"runtime"
)

const networkHint = "network: none is enforced only on Linux and macOS"

func networkMechanism() string {
	return ""
}

func cutNetwork(cmd *exec.Cmd) error {
	return fmt.Errorf("the cli driver can't cut a command's network on %s", runtime.GOOS)
}
