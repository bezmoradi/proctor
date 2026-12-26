#!/bin/sh
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/prove/lib.sh
project panics
code <<'G'
func Div(a, b int) int { return a / b }

func And(a, b int) bool { return b != 0 && a/b > 1 }

func AndLate(a, b int) bool { return a/b > 1 && b != 0 }

func Or(a, b int) bool { return b == 0 || a%b == 0 }

func OrLate(a, b int) bool {
	return b != 0 || a%b == 0
}

func Early(a, b int) int {
	if b == 0 {
		return 0
	}
	a /= b
	return a
}

func EarlyWrong(a, b int) int {
	if b == 1 {
		return a
	}
	a /= b
	return a
}

func Shift(a, n int) int { return a << n }

func Explicit(a uint8) uint8 {
	if a > 200 {
		panic("too large")
	}
	return a
}

func Unused(a, b int) int {
	_ = a / b
	return a
}
G
rules <<'Y'
  - { id: DIV-1, name: a division by zero panics, function: calc.Div, requires: ["a == 1"], ensures: ["true"] }
  - { id: DIV-2, name: a division by another number doesn't, function: calc.Div, requires: ["b != 0"], ensures: ["true"] }
  - { id: AND-1, name: a condition before && guards the division, function: calc.And, ensures: ["b != 0 || !result"] }
  - { id: AND-2, name: a condition after && doesn't, function: calc.AndLate, requires: ["a == 1"], ensures: ["true"] }
  - { id: OR-1, name: a condition before || guards the division, function: calc.Or, ensures: ["b != 0 || result"] }
  - { id: OR-2, name: a wrong condition before || doesn't, function: calc.OrLate, requires: ["a == 1"], ensures: ["true"] }
  - { id: EARLY-1, name: an early return guards the division, function: calc.Early, ensures: ["b != 1 || result == a"] }
  - { id: EARLY-2, name: a wrong early return doesn't, function: calc.EarlyWrong, requires: ["a == 1"], ensures: ["true"] }
  - { id: SHIFT-1, name: a negative shift count panics, function: calc.Shift, requires: ["a == 1", "n >= -1"], ensures: ["true"] }
  - { id: SHIFT-2, name: any other shift count doesn't, function: calc.Shift, requires: ["n >= 0"], ensures: ["true"] }
  - { id: PANIC-1, name: a panic that is reached breaks the proof, function: calc.Explicit, requires: ["a <= 201"], ensures: ["result == a"] }
  - { id: PANIC-2, name: a panic that isn't reached doesn't, function: calc.Explicit, requires: ["a <= 200"], ensures: ["result == a"] }
  - { id: UNUSED-1, name: a division nobody reads still panics, function: calc.Unused, requires: ["a == 1"], ensures: ["result == a"] }
Y
prove
