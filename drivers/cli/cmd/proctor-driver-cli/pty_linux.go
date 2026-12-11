//go:build linux

package main

import (
	"strconv"
	"syscall"
	"unsafe"
)

const getTermios = syscall.TCGETS

func openMaster() (int, string, error) {
	fd, err := syscall.Open("/dev/ptmx", syscall.O_RDWR|syscall.O_NOCTTY|syscall.O_CLOEXEC, 0)
	if err != nil {
		return -1, "", err
	}
	var unlock int32
	if err := ioctl(fd, syscall.TIOCSPTLCK, unsafe.Pointer(&unlock)); err != nil {
		_ = syscall.Close(fd)
		return -1, "", err
	}
	var n uint32
	if err := ioctl(fd, syscall.TIOCGPTN, unsafe.Pointer(&n)); err != nil {
		_ = syscall.Close(fd)
		return -1, "", err
	}
	return fd, "/dev/pts/" + strconv.FormatUint(uint64(n), 10), nil
}
