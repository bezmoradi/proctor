//go:build !(linux || darwin)

package main

import (
	"errors"
	"os"
	"os/exec"
)

const canTerminal = false

var errNoTerminal = errors.New("a terminal is only on Linux and macOS")

func openTerminal(cols, rows int) (*os.File, *os.File, error) { return nil, nil, errNoTerminal }

func resizeTerminal(master *os.File, cols, rows int) error { return errNoTerminal }

func lineSettings(master *os.File) (bool, bool, error) { return false, false, errNoTerminal }

func onTerminal(cmd *exec.Cmd, slave *os.File) {}
