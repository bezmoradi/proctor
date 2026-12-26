#!/bin/sh
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/prove/lib.sh
project packages
mkdir -p calc/limits
printf 'package limits\n\nconst Most = 100\n' >calc/limits/limits.go
code <<'G'
import (
	"math"

	"example.invalid/calc/calc/limits"
)

func Cap(a int32) int32 {
	if a > limits.Most {
		return limits.Most
	}
	if a == math.MinInt32 {
		return 0
	}
	return a
}

func Here(a int8) int8 { return local(a) }
G
printf 'package calc\n\nfunc Only(a int8) int8 { return a }\n\nfunc local(a int8) int8 { return a }\n' >calc/only_"$(uname -s | tr '[:upper:]' '[:lower:]')".go
printf 'package calc\n\nfunc Only(a int8) int8 { return 0 }\n\nfunc local(a int8) int8 { return a }\n' >calc/only_plan9.go
printf 'package calc\n\nfunc InTest(a int8) int8 { return a }\n' >calc/calc_test.go
printf 'package main\n\nfunc Top(a int8) int8 { return a }\n\nfunc main() {}\n' >main.go
rules <<'Y'
  - { id: CAP-1, name: a constant of another package counts, function: calc.Cap, ensures: ["result <= 100", "result > -2147483648"] }
  - { id: CAP-2, name: a constant of another package is wrong, function: calc.Cap, requires: ["a == 100"], ensures: ["result <= 99"] }
  - { id: ONLY-1, name: the file for this system counts, function: calc.Only, ensures: ["result == a"] }
  - { id: ONLY-2, name: the file for another system counts, function: calc.Only, requires: ["a == 1"], ensures: ["result == 0"] }
  - { id: TEST-1, name: a function of a test isn't there, function: calc.InTest, ensures: ["true"] }
  - { id: TOP-1, name: a function at the top of the repository, function: .Top, ensures: ["result == a"] }
Y
prove
