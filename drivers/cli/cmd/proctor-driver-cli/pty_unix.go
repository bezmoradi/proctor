//go:build linux || darwin

package main

import (
	"os"
	"os/exec"
	"syscall"
	"unsafe"
)

const canTerminal = true

func ioctl(fd int, req uint, arg unsafe.Pointer) error {
	if _, _, errno := syscall.Syscall(syscall.SYS_IOCTL, uintptr(fd), uintptr(req), uintptr(arg)); errno != 0 {
		return errno
	}
	return nil
}

type winsize struct {
	rows, cols, x, y uint16
}

func openTerminal(cols, rows int) (*os.File, *os.File, error) {
	fd, name, err := openMaster()
	if err != nil {
		return nil, nil, err
	}
	slave, err := os.OpenFile(name, os.O_RDWR|syscall.O_NOCTTY, 0)
	if err != nil {
		_ = syscall.Close(fd)
		return nil, nil, err
	}
	ws := winsize{rows: uint16(rows), cols: uint16(cols)}
	if err := ioctl(fd, syscall.TIOCSWINSZ, unsafe.Pointer(&ws)); err != nil {
		_ = syscall.Close(fd)
		_ = slave.Close()
		return nil, nil, err
	}
	if err := syscall.SetNonblock(fd, true); err != nil {
		_ = syscall.Close(fd)
		_ = slave.Close()
		return nil, nil, err
	}
	return os.NewFile(uintptr(fd), "/dev/ptmx"), slave, nil
}

func resizeTerminal(master *os.File, cols, rows int) error {
	conn, err := master.SyscallConn()
	if err != nil {
		return err
	}
	ws := winsize{rows: uint16(rows), cols: uint16(cols)}
	var ierr error
	if err := conn.Control(func(fd uintptr) { ierr = ioctl(int(fd), syscall.TIOCSWINSZ, unsafe.Pointer(&ws)) }); err != nil {
		return err
	}
	return ierr
}

func lineSettings(master *os.File) (echo, canonical bool, err error) {
	conn, err := master.SyscallConn()
	if err != nil {
		return false, false, err
	}
	var t syscall.Termios
	var ierr error
	if err := conn.Control(func(fd uintptr) { ierr = ioctl(int(fd), getTermios, unsafe.Pointer(&t)) }); err != nil {
		return false, false, err
	}
	if ierr != nil {
		return false, false, ierr
	}
	return t.Lflag&syscall.ECHO != 0, t.Lflag&syscall.ICANON != 0, nil
}

func onTerminal(cmd *exec.Cmd, slave *os.File) {
	cmd.Stdin, cmd.Stdout, cmd.Stderr = slave, slave, slave
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cmd.SysProcAttr.Setsid, cmd.SysProcAttr.Setctty, cmd.SysProcAttr.Ctty = true, true, 0
	cmd.SysProcAttr.Setpgid, cmd.SysProcAttr.Pgid = false, 0
}
