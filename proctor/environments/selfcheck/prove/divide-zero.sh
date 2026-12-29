#!/bin/sh
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/prove/lib.sh
project divide-zero
code <<'G'
import "errors"

func Rem(a, b int64) int64 { return a % b }

func Tenth(n int16) int16 { return n / 10 }

func Share(total, people int) (each int, err error) {
	if people == 0 {
		return 0, errors.New("nobody")
	}
	return total / people, nil
}

func Middle(x []int) int { return x[len(x)/2] }

func Count(n, step int) int {
	c := 0
	for at := 0; at < n; at += step {
		c++
	}
	return c
}
G
rules <<'Y'
  - { id: SHARE, name: a condition before the division, function: calc.Share, ensures: ["err == nil || people == 0", "people == 0 || each == total / people || people == -1"] }
  - { id: SHARE-ZERO, name: a rule that divides by zero, function: calc.Share, ensures: ["each <= total / people"] }
  - { id: ASKED-ZERO, name: a promise that divides by zero, function: calc.Tenth, requires: ["100 / n > 1"], ensures: ["result >= 0"] }
  - { id: ASKED-LATER, name: an earlier promise keeps zero out, function: calc.Tenth, requires: ["n > 0", "100 % n == 0"], ensures: ["result <= 10"] }
  - { id: SUM-ZERO, name: a divisor in parentheses, function: calc.Rem, requires: ["b != 0", "a % (b - 1) == 0"], ensures: ["result == a % b"] }
  - { id: NEVER, name: a zero written out, function: calc.Tenth, ensures: ["result == n / 0"] }
  - { id: NO-NUMBER, name: a list divided, function: calc.Middle, requires: ["len(x) > 0"], ensures: ["result == x / 2"] }
  - { id: LOOP-ZERO, name: a rule at a loop that divides by zero, function: calc.Count, requires: ["n >= 0", "n < 1000", "step >= 0"], ensures: ["result >= 0"], loops: [{ loop: "for at := 0; at < n; at += step", keeps: ["at % step == 0"], decreases: "n - at" }] }
Y
prove
proctor validate | grep -o 'proofs\.division' | sort -u
