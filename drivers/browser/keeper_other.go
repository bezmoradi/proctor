//go:build !unix

package browser

import (
	"os"
	"os/exec"
	"os/signal"
)

func detach(cmd *exec.Cmd) {}

func ignoreSignals() {
	signal.Ignore(os.Interrupt)
}
