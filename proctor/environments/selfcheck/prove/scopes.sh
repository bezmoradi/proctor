#!/bin/sh
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/prove/lib.sh
project scopes
code <<'G'
type Cents int32

const Fee Cents = 3

const (
	_ = iota
	One
	Two
)

func Shadow(a int32) int32 {
	x := a
	{
		x := x
		x = 7
		_ = x
	}
	if x := a; x > 0 {
		x = 9
	}
	return x
}

func Outer(a int32) int32 {
	x := a
	{
		x = 7
	}
	return x
}

func Named(a Cents) (total Cents) {
	if a < 0 {
		return
	}
	total = 5
	if a < 10 {
		return a + Fee
	}
	return
}

func Swap(a, b int16) int16 {
	a, b = b, a
	return a - b
}

func Steps(a uint8) uint8 {
	var x, y uint8 = a, Two
	var zero uint8
	x++
	y--
	x += y
	x <<= One
	x &^= 1
	x |= zero
	return x
}

func Reassigned(a int8) int8 {
	a = 1
	return a
}

func Both(a, b bool) (either bool) {
	if a {
		either = true
	} else if b {
		either = b
	} else {
		either = a && b
	}
	return either
}
G
rules <<'Y'
  - { id: SHADOW-1, name: an inner variable leaves the outer one alone, function: calc.Shadow, ensures: ["result == a"] }
  - { id: SHADOW-2, name: an assignment in a block reaches the outer variable, function: calc.Outer, requires: ["a == 1"], ensures: ["result == a"] }
  - { id: NAMED-1, name: a bare return gives the named result, function: calc.Named, ensures: ["a >= 0 || total == 0", "a < 0 || a >= 10 || total == a + 3", "a < 10 || total == 5"] }
  - { id: NAMED-2, name: a bare return gives the parameter, function: calc.Named, requires: ["a == 10"], ensures: ["total == a"] }
  - { id: SWAP-1, name: both sides of an assignment are read first, function: calc.Swap, requires: ["a >= 0", "b >= 0"], ensures: ["result == b - a"] }
  - { id: SWAP-2, name: an assignment happens from left to right, function: calc.Swap, requires: ["a == 1", "b == 2"], ensures: ["result == 0"] }
  - { id: STEPS-1, name: each step counts, function: calc.Steps, requires: ["a <= 100"], ensures: ["result == 2 * (a + 2)"] }
  - { id: STEPS-2, name: a step is left out, function: calc.Steps, requires: ["a == 1"], ensures: ["result == 2 * (a + 1)"] }
  - { id: INPUT-1, name: a rule reads the parameter as it was given, function: calc.Reassigned, ensures: ["result == 1"] }
  - { id: INPUT-2, name: a rule reads the parameter as the code left it, function: calc.Reassigned, requires: ["a == 5"], ensures: ["result == a"] }
  - { id: BOTH-1, name: truth values join over the branches, function: calc.Both, ensures: ["either == (a || b)"] }
  - { id: BOTH-2, name: truth values join the wrong way, function: calc.Both, requires: ["a", "!b"], ensures: ["either == (a && b)"] }
Y
prove
