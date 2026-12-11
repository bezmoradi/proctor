//go:build darwin

package main

import (
	"bytes"
	"syscall"
	"unsafe"
)

const getTermios = syscall.TIOCGETA

func openMaster() (int, string, error) {
	fd, err := syscall.Open("/dev/ptmx", syscall.O_RDWR|syscall.O_NOCTTY|syscall.O_CLOEXEC, 0)
	if err != nil {
		return -1, "", err
	}
	fail := func(err error) (int, string, error) {
		_ = syscall.Close(fd)
		return -1, "", err
	}
	if err := ioctl(fd, syscall.TIOCPTYGRANT, nil); err != nil {
		return fail(err)
	}
	if err := ioctl(fd, syscall.TIOCPTYUNLK, nil); err != nil {
		return fail(err)
	}
	var name [128]byte
	if err := ioctl(fd, syscall.TIOCPTYGNAME, unsafe.Pointer(&name)); err != nil {
		return fail(err)
	}
	end := bytes.IndexByte(name[:], 0)
	if end < 0 {
		end = len(name)
	}
	return fd, string(name[:end]), nil
}
