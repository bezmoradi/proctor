//go:build !unix

package main

import (
	"errors"
	"os"
)

const keeperArg = "-process-keeper"

var errNoGroups = errors.New("process groups are only on Unix systems")

func keeperChild() int { return 1 }

func signalGroup(group int, name string) error { return errNoGroups }

func signalProcess(p *os.Process, name string) error { return errNoGroups }

func exitSignal(ps *os.ProcessState) string { return "" }

func ignoreStops() {}

func readNow(f *os.File, b []byte) int { return 0 }
