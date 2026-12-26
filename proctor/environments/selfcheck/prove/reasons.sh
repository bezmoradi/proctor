#!/bin/sh
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/prove/lib.sh
project reasons
code <<'G'
func Shrinks(x []uint8) (r int8) {
	for len(x) > 0 {
		r++
		x = x[1:]
	}
	return
}

func Labelled(x []int8) (r int) {
outer:
	for i := 0; i < len(x); i++ {
		if x[i] == 8 {
			continue outer
		}
		r++
	}
	return
}
G
rules <<'Y'
  - { id: OUTSIDE-1, name: n, function: calc.Shrinks, ensures: ["r != 9"], loops: [{ loop: "for len(x) > 0", keeps: ["r < 0 || r >= turns || x[r] >= 0"] }] }
  - { id: LABEL-1, name: n, function: calc.Labelled, ensures: ["r >= 0"], loops: [{ loop: "for i := 0; i < len(x); i++", keeps: ["r >= 0"] }] }
  - { id: LABEL-2, name: n, function: calc.Labelled, ensures: ["r >= 0"] }
Y
prove
