//go:build !unix

package main

import "os/exec"

const canStop = false

func ownGroup(cmd *exec.Cmd) {}

func stopGroup(cmd *exec.Cmd) {}

func groupRunning(cmd *exec.Cmd) bool { return false }

func killGroup(cmd *exec.Cmd) {
	if cmd.Process == nil {
		return
	}
	_ = cmd.Process.Kill()
}

func ownSession(cmd *exec.Cmd) {}
