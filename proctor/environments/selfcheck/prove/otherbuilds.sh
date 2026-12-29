#!/bin/sh
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/prove/lib.sh
project otherbuilds
code <<'G'
import "errors"

var limit = 10

var mode = "safe"

var closed = []string{"exec", "write"}

var errLate = errors.New("late")

var most = 3

func Cap(n int) int { return min(n, limit) }

func Safe() bool { return mode == "safe" }

func First() string { return closed[0] }

func Late(n int) error {
	if n > most {
		return errLate
	}
	return nil
}
G
code calc/big.go <<'G'
func init() { limit = 1000 }
G
printf '//go:build big\n\n%s\n' "$(cat calc/big.go)" >calc/big.go
printf '//go:build slow\n\npackage calc\n\nfunc init() { errLate = nil }\n' >calc/slow_test.go
rules <<'Y'
  - { id: CAP, name: a number that a file behind a build tag changes, function: calc.Cap, ensures: ["result <= 10"] }
  - { id: SAFE, name: a text that the linker can set, function: calc.Safe, ensures: ["result"] }
  - { id: FIRST, name: texts in a list are out of the linker's reach, function: calc.First, ensures: ["result == \"exec\""] }
  - { id: LATE, name: a file of tests is in no build, function: calc.Late, ensures: ["result == nil || n > 3"] }
Y
trusted() { proctor prove --log off 2>&1 | grep -vE "^  compared|^(int and uint|$)"; }
trusted
echo "== the tag is set"
GOFLAGS=-tags=big trusted
echo "== the linker sets it"
GOFLAGS=-ldflags=-X=example.invalid/calc/calc.mode=wild trusted
echo "== the linker sets another one"
GOFLAGS=-ldflags=-X=example.invalid/calc/calc.modest=wild trusted
