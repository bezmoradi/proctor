#!/bin/sh
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/prove/lib.sh
project numbers
code <<'G'
func Near(a, b int32) int64 { return (int64(a) - int64(b)) / 1000000 * 1000000 }

func Down(total int64) int64 { return total / 1000000 }
G
rules <<'Y'
  - { id: NEAR-1, name: a difference in millions, function: calc.Near, ensures: ["result - (a - b) < 1000000 && result - (a - b) > -1000000"] }
  - { id: DOWN-1, name: a number rounded down, function: calc.Down, requires: ["0 <= total"], ensures: ["result * 1000000 >= total"] }
Y
prove | sed '/^  with: /,/^  gives: / s/[0-9][0-9]*$/N/'
