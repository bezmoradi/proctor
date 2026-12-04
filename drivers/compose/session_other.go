//go:build !unix

package compose

import (
	"os"
	"os/exec"
	"os/signal"
)

func ownSession(cmd *exec.Cmd) {}

func ignoreSignals() {
	signal.Ignore(os.Interrupt)
}

func ownGroup(cmd *exec.Cmd) {}

func killGroup(cmd *exec.Cmd) {
	if cmd.Process != nil {
		_ = cmd.Process.Kill()
	}
}

func appendFile(path string, b []byte) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_APPEND|os.O_CREATE, 0o600)
	if err != nil {
		return err
	}
	_, err = f.Write(b)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	return err
}
