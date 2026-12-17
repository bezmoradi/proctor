//go:build darwin

package main

import (
	"os"
	"syscall"
	"time"
)

const (
	canMeasure  = true
	bytesPerKiB = 1024
)

func resourceUsage(ps *os.ProcessState) *usage {
	ru, ok := ps.SysUsage().(*syscall.Rusage)
	if !ok {
		return nil
	}
	return &usage{user: time.Duration(ru.Utime.Nano()), system: time.Duration(ru.Stime.Nano()), maxRSSKiB: ru.Maxrss / bytesPerKiB}
}
