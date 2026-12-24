package browser

import (
	"os/exec"
	"syscall"
)

func dieWithDriver(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Pdeathsig: syscall.SIGKILL}
}
