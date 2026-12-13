//go:build !linux && !darwin

package main

import "os"

const canMeasure = false

func resourceUsage(ps *os.ProcessState) *usage { return nil }
