//go:build linux

package main

import "syscall"

const getTermios = syscall.TCGETS
