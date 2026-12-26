#!/bin/sh
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/prove/lib.sh
project cases
code <<'G'
func None() int { return 5 }

func Byte(a uint8) uint8 { return a }

func Pair(a bool, b int8) bool { return a && b > 3 }

func Wide(a, b int64) int64 {
	if a > 1000 {
		return b >> 3
	}
	return a ^ b
}
G
rules <<'Y'
  - { id: NONE, name: one input, function: calc.None, ensures: ["result == 5"] }
  - { id: BYTE, name: every input, function: calc.Byte, ensures: ["result == a"] }
  - { id: PAIR, name: every input, function: calc.Pair, ensures: ["a || !result"] }
  - { id: WIDE, name: chosen inputs, function: calc.Wide, ensures: ["a <= 1000 || result <= 1152921504606846975"] }
Y
proctor prove >"$tmp/first"
echo "exit $?"
head -n 6 "$tmp/first"
proctor prove | cmp - "$tmp/first" && echo "another run compares the same"
sed -nE 's/^  compared: .* in ([0-9]+) cases$/\1/p' "$tmp/first" | tail -n 1 | awk '{ print ($1 > 500 ? "more than 500" : "only " $1) }'
