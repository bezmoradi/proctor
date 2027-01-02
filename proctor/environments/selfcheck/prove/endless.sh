#!/bin/sh
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/prove/lib.sh
project endless
code <<'G'
func Skip(s string) int {
	i := 0
	for {
		if i >= len(s) || s[i] != ' ' {
			return i
		}
		i++
	}
}

func Broken(s string) int {
	i := 0
	for {
		if i >= len(s) || s[i] != ' ' {
			return i - 1
		}
		i++
	}
}

func Halve(n uint8) int {
	turns := 0
	for {
		if n == 0 {
			break
		}
		n /= 2
		turns++
	}
	return turns
}

func Count(n uint8) int {
	for i := 0; ; i++ {
		if i >= int(n) {
			return i
		}
	}
}

func Called(s string) int { return Skip(s) }

func Spin(n int8) int8 {
	for {
		if n > 0 {
			return n
		}
	}
}

func Never() int {
	for {
	}
}
G
rules <<'Y'
  - id: SKIP-1
    name: never negative and never past the end
    function: calc.Skip
    ensures: ["result >= 0", "result <= len(s)"]
    loops: [{ loop: "for", keeps: ["i >= 0", "i <= len(s)"], decreases: "len(s) - i" }]
  - id: SKIP-2
    name: no proof that it ends
    function: calc.Skip
    ensures: ["result >= 0"]
    loops: [{ loop: "for", keeps: ["i >= 0", "i <= len(s)"] }]
  - id: BROKEN-1
    name: never negative
    function: calc.Broken
    ensures: ["result >= 0"]
    loops: [{ loop: "for", keeps: ["i >= 0", "i <= len(s)"], decreases: "len(s) - i" }]
  - id: HALVE-1
    name: a break is the only way out
    function: calc.Halve
    ensures: ["(result == 0) == (n == 0)"]
    loops: [{ loop: "for", keeps: ["turns >= 0", "turns <= 255 - n", "before(n) != 0 || n == 0 && turns == 0", "n != 0 || before(n) == 0 || turns > 0"], decreases: "n" }]
  - { id: HALVE-2, name: followed turn by turn, function: calc.Halve, ensures: ["result <= 8"] }
  - { id: HALVE-3, name: a wrong rule, function: calc.Halve, ensures: ["result <= 7"] }
  - id: COUNT-1
    name: a counter and no condition
    function: calc.Count
    ensures: ["result == n"]
    loops: [{ loop: "for i := 0; ; i++", keeps: ["i >= 0", "i <= n"], decreases: "n - i" }]
  - { id: CALLED-1, name: in a called function, function: calc.Called, requires: ["len(s) <= 3"], ensures: ["result >= 0"] }
  - id: SPIN-1
    name: it may run for ever
    function: calc.Spin
    ensures: ["result > 0"]
    loops: [{ loop: "for", decreases: "n" }]
  - id: NEVER-1
    name: it never ends
    function: calc.Never
    ensures: ["1 == 2"]
Y
prove
