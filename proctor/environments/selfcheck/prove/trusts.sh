#!/bin/sh
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/prove/lib.sh
project trusts
code <<'G'
import (
	"errors"
	"fmt"
	"slices"
	"strings"
)

var errNothing = errors.New("nothing to charge")

func Charge(spent, limit, amount int64) int64 {
	if amount <= 0 || amount > limit-spent {
		return spent
	}
	return spent + amount
}

func Same(n int) int { return n }

func Zone(line string) string {
	zone, _, _ := strings.Cut(line, "/")
	return zone
}

func Checked(line string) (string, error) {
	if !strings.HasPrefix(line, "/") {
		return "", fmt.Errorf("%q has no slash in front", line)
	}
	return Zone(line[1:]), nil
}

func Paid(amount int64) error {
	if amount == 0 {
		return errNothing
	}
	return nil
}

func Known(x []int, n int) bool { return slices.Contains(x, n) }
G
rules <<'Y'
  - { id: ALONE, name: nothing but the code, function: calc.Same, ensures: ["result == n"] }
  - { id: CALLERS, name: rules for the caller, function: calc.Charge, requires: ["spent <= limit", "amount != 7"], ensures: ["result <= limit"] }
  - { id: LIBRARY, name: a call of the library, function: calc.Zone, ensures: ["len(result) <= len(line)"] }
  - { id: WITHIN, name: calls in a called function count too, function: calc.Checked, requires: ["len(line) > 0"], ensures: ["result2 == nil || len(result1) == 0"] }
  - { id: VARIABLE, name: an error made before the program starts, function: calc.Paid, ensures: ["result == nil || amount == 0"] }
  - { id: GENERIC, name: a generic function of the library, function: calc.Known, ensures: ["len(x) > 0 || !result"] }
  - { id: WRONG, name: a broken proof rests on nothing, function: calc.Charge, requires: ["spent <= limit"], ensures: ["result < limit"] }
Y
proctor prove 2>&1 | grep -E "^[A-Z]+ +[A-Z]+  |trusts:|RESULT"
proctor prove --json | python3 -c 'import json, sys
for p in json.load(sys.stdin)["proofs"]:
    print(p["id"], p.get("trusts"))'
