//go:build linux

package main

import (
	"fmt"
	"os"
	"os/exec"
	"syscall"
)

const (
	networkHint    = "creating the namespaces failed, as it does where unprivileged user namespaces are turned off: Ubuntu's AppArmor allows them only with sysctl kernel.apparmor_restrict_unprivileged_userns=0, other systems need user.max_user_namespaces above 0, and a container needs a seccomp profile and capabilities that allow them"
	networkSockets = "Unix sockets at a path stay open, so a program that asks another process to connect for it, such as docker run through Docker's socket, or a name lookup a local service answers through one, isn't stopped"
)

func networkMechanism() string {
	ns := "a new user namespace that maps only Proctor's user and group, and a new network namespace"
	if os.Geteuid() == 0 {
		ns = "a new network namespace (Proctor runs as root, so no user namespace)"
	}
	return fmt.Sprintf("%s, which has only a loopback interface, down, so no IP connection, listener or datagram reaches anything, loopback included; the program and everything it starts stay in it. %s", ns, networkSockets)
}

func cutNetwork(cmd *exec.Cmd) error {
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	a := cmd.SysProcAttr
	a.Cloneflags |= syscall.CLONE_NEWNET
	if uid := os.Geteuid(); uid != 0 {
		gid := os.Getegid()
		a.Cloneflags |= syscall.CLONE_NEWUSER
		a.UidMappings = []syscall.SysProcIDMap{{ContainerID: uid, HostID: uid, Size: 1}}
		a.GidMappings = []syscall.SysProcIDMap{{ContainerID: gid, HostID: gid, Size: 1}}
		a.GidMappingsEnableSetgroups = false
	}
	return nil
}
