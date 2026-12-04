//go:build !unix

package runner

import "os/exec"

func ownSession(cmd *exec.Cmd) {}

func ignoreUnixSignals() {}

func containerUser() string { return "" }
