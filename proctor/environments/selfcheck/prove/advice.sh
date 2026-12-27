#!/bin/sh
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/prove/lib.sh
project advice
code <<'G'
func Up(total int64) int64 {
	if total%1000000 != 0 {
		return total/1000000 + 1
	}
	return total / 1000000
}
G
rules <<'Y'
  - { id: UP-1, name: a price rounded up covers the total, function: calc.Up, requires: ["0 <= total"], ensures: ["result * 1000000 >= total"] }
Y
prove
