#!/bin/sh
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/prove/lib.sh
project nested
code <<'G'
func Remainders(a, b int16) int16 {
	return ((((((((((((((a%97 + b)%97 + b)%97 + b)%97 + b)%97 + b)%97 + b)%97 + b)%97 + b)%97 + b)%97 + b)%97 + b)%97 + b)%97 + b)%97 + b)%97
}

func Shifts(b int16, n uint8) int16 {
	return b>>n>>n>>n>>n>>n>>n>>n>>n>>n>>n>>n>>n>>n>>n>>n>>n>>n>>n>>n>>n
}
G
rules <<'Y'
  - { id: REMAINDERS, name: n, function: calc.Remainders, ensures: ["result < 97"] }
  - { id: SHIFTS, name: n, function: calc.Shifts, requires: ["b >= 0"], ensures: ["result >= 0"] }
Y
prove
