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

func Stack(n uint8) (s int) {
	q := []uint8{n % 6}
	for len(q) > 0 {
		v := q[len(q)-1]
		q = q[:len(q)-1]
		s = s*3 + int(v)
		if v > 1 {
			q = append(q, v/2, v-v/2-1)
		}
	}
	return
}

func Far(x []uint8) (r int) {
	if len(x) > 1000000 {
		panic("far")
	}
	for i := 0; i < len(x); i++ {
		r++
	}
	return
}
G
rules <<'Y'
  - { id: OUTSIDE-1, name: n, function: calc.Shrinks, ensures: ["r != 9"], loops: [{ loop: "for len(x) > 0", keeps: ["r < 0 || r >= turns || x[r] >= 0"] }] }
  - { id: LABEL-1, name: n, function: calc.Labelled, ensures: ["r >= 0"], loops: [{ loop: "for i := 0; i < len(x); i++", keeps: ["r >= 0"] }] }
  - { id: LABEL-2, name: n, function: calc.Labelled, ensures: ["r >= 0"] }
  - { id: LONG-1, name: n, function: calc.Stack, ensures: ["true"] }
  - { id: LONG-2, name: n, function: calc.Far, ensures: ["r >= 0"], loops: [{ loop: "for i := 0; i < len(x); i++", keeps: ["r >= 0", "r == i"] }] }
Y
prove
