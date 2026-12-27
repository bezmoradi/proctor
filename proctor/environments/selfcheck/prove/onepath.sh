#!/bin/sh
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/prove/lib.sh
project onepath
code <<'G'
func Odd(x []int8) []int8 {
	var out []int8
	for _, v := range x {
		if v%2 != 0 {
			out = append(out, v)
		}
	}
	return out
}
G
rules <<'Y'
  - { id: ODD-1, name: every odd item is kept, function: calc.Odd, requires: ["len(x) <= 3"], ensures: ["every(i, 0, len(x), x[i] != 1 || some(j, 0, len(result), result[j] == x[i]))"] }
  - { id: ODD-2, name: every item is kept, function: calc.Odd, requires: ["len(x) <= 3"], ensures: ["every(i, 0, len(x), some(j, 0, len(result), result[j] == x[i]))"] }
Y
prove
