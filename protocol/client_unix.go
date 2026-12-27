//go:build unix

package protocol

import (
	"os/exec"
	"syscall"
)

func ownSession(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
}

func printStacks(cmd *exec.Cmd) {
	_ = cmd.Process.Signal(syscall.SIGQUIT)
	_ = cmd.Process.Signal(syscall.SIGCONT)
}

func killGroup(cmd *exec.Cmd) {
	_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	_ = cmd.Process.Kill()
}
