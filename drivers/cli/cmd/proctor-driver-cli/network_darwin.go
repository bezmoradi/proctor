//go:build darwin

package main

import (
	"fmt"
	"os"
	"os/exec"
)

const (
	sandboxExec    = "/usr/bin/sandbox-exec"
	denyNetwork    = `(version 1)(allow default)(deny network-outbound (remote ip))(deny network-inbound (local ip))(deny network-bind (local ip))(deny network-outbound (literal "/private/var/run/mDNSResponder"))`
	networkHint    = "the driver needs macOS's " + sandboxExec + ", which ships with macOS"
	networkSockets = "Unix sockets at a path stay open, except the name service's, so a program that asks another process to connect for it, such as docker run through Docker's socket, or a system service, isn't stopped"
)

func networkMechanism() string {
	return fmt.Sprintf("macOS's sandbox-exec, with a profile that denies every IP connection, listener and datagram, loopback included, and the name service's socket, so names don't resolve either; the program and everything it starts stay in that sandbox. %s", networkSockets)
}

func cutNetwork(cmd *exec.Cmd) error {
	fi, err := os.Stat(sandboxExec)
	if err != nil || !fi.Mode().IsRegular() {
		return fmt.Errorf("%s isn't there", sandboxExec)
	}
	cmd.Args = append([]string{sandboxExec, "-p", denyNetwork, cmd.Path}, cmd.Args[1:]...)
	cmd.Path = sandboxExec
	return nil
}
