//go:build darwin

package main

import "syscall"

const getTermios = syscall.TIOCGETA
