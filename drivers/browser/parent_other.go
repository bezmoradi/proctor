//go:build !linux

package browser

import "os/exec"

func dieWithDriver(*exec.Cmd) {}
