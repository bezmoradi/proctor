#!/bin/sh
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/prove/lib.sh
project undecided
code <<'G'
func Times(a, b uint64) uint64 { return a * b }
G
rules <<'Y'
  - { id: HARD-1, name: a question too hard, function: calc.Times, requires: ["a < 4294967296", "b < 4294967296"], ensures: ["result == a * b"], refuses: ["a > 1 && b > 1 && result == 9223372036854775783"] }
Y
prove
