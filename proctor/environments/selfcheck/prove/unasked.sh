#!/bin/sh
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/prove/lib.sh
project unasked
code <<'G'
import "errors"

var errGone = errors.New("gone")

func Never(n int) (int, bool) { return n, false }

func Failing(n int) (int, error) { return n, errGone }

func Sometimes(n int) (int, error) {
	if n < 0 {
		return 0, errGone
	}
	return n, nil
}

func Nothing(x []int) []int { return nil }

func Positive(x []int) []int {
	var out []int
	for _, n := range x {
		if n > 0 {
			out = append(out, n)
		}
	}
	return out
}

func Fine(n int) (int, error) { return 1, nil }
G
rules <<'Y'
  - { id: NEVER, name: a truth that is never given, function: calc.Never, ensures: ["!result2 || result1 > 1000"] }
  - { id: FAILING, name: an error that always comes, function: calc.Failing, ensures: ["result2 != nil || result1 > 1000"] }
  - { id: OTHER-WAY, name: the condition stands last, function: calc.Failing, ensures: ["n < 5 || (result1 > 1000 || result2 != nil)"] }
  - { id: SOMETIMES, name: an error that comes for some inputs, function: calc.Sometimes, ensures: ["result2 != nil || result1 == n", "result2 == nil || result1 == 0"] }
  - { id: ONLY-FAILS, name: requires leaves only the inputs that fail, function: calc.Sometimes, requires: ["n < -5"], ensures: ["result2 != nil || result1 > 1000", "result1 == 0"] }
  - { id: NOTHING, name: a list that is always empty, function: calc.Nothing, ensures: ["every(i, 0, len(result), result[i] > 0)"] }
  - { id: POSITIVE, name: a list with items for some inputs, function: calc.Positive, requires: ["len(x) <= 2"], ensures: ["every(i, 0, len(result), result[i] > 0)"] }
  - { id: FINE, name: an error that never comes, function: calc.Fine, ensures: ["result2 != nil || result1 == 1"] }
Y
prove
