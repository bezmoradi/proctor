//go:build !unix

package protocol

import "os/exec"

func ownSession(_ *exec.Cmd) {}

func printStacks(_ *exec.Cmd) {}

func killGroup(cmd *exec.Cmd) {
	_ = cmd.Process.Kill()
}
