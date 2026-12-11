//go:build linux || darwin

package main

import (
	"syscall"
	"unsafe"
)

func isTerminal(fd int) bool {
	var t syscall.Termios
	_, _, errno := syscall.Syscall(syscall.SYS_IOCTL, uintptr(fd), uintptr(getTermios), uintptr(unsafe.Pointer(&t)))
	return errno == 0
}
