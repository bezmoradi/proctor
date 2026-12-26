#!/bin/sh
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/prove/lib.sh
project rooms
code <<'G'
func Copy(x []int) []int {
	out := make([]int, 0, len(x))
	for _, v := range x {
		out = append(out, v)
	}
	return out
}

func Positive(x []int) []int {
	out := make([]int, 0, len(x))
	for _, v := range x {
		if v > 0 {
			out = append(out, v)
		}
	}
	return out
}

func Tight(x []int) []int {
	out := make([]int, 0, len(x)/2)
	for _, v := range x {
		out = append(out, v)
	}
	return out
}

func Twice(x []int) []int {
	out := make([]int, 0, 2*len(x))
	for _, v := range x {
		out = append(out, v, v)
	}
	return out
}

func Small(x []int8) []int8 {
	z := make([]int8, 0, len(x))
	for _, v := range x {
		z = append(z, v)
	}
	return z
}

func Place(x []int8) []int8 {
	z := x[:0]
	for _, v := range x {
		if v != 0 {
			z = append(z, v)
		}
	}
	return z
}

func Down(x []int) []int {
	out := make([]int, 0, len(x))
	for i := len(x) - 1; i >= 0; i-- {
		out = append(out, x[i])
	}
	return out
}
G
rules <<'Y'
  - { id: ROOM-1, name: a list with room for every item is a copy, function: calc.Copy, ensures: ["len(result) == len(x)", "every(k, 0, len(x), result[k] == x[k])"], loops: [{ loop: "for _, v := range x", keeps: ["len(out) == turns", "every(k, 0, len(out), out[k] == x[k])"] }] }
  - { id: ROOM-2, name: a list with room for every item holds some of them, function: calc.Positive, ensures: ["every(k, 0, len(result), result[k] > 0)"], loops: [{ loop: "for _, v := range x", keeps: ["len(out) <= turns", "every(k, 0, len(out), out[k] > 0)"] }] }
  - { id: ROOM-3, name: a list with too little room grows, function: calc.Tight, ensures: ["len(result) == len(x)", "every(k, 0, len(x), result[k] == x[k])"], loops: [{ loop: "for _, v := range x", keeps: ["len(out) == turns", "every(k, 0, len(out), out[k] == x[k])"] }] }
  - { id: ROOM-4, name: a list with room for every item may be longer, function: calc.Copy, ensures: ["len(result) < len(x)"], loops: [{ loop: "for _, v := range x", keeps: ["len(out) == turns"] }] }
  - { id: ROOM-5, name: two items for each and the rule that says so, function: calc.Twice, requires: ["len(x) <= 1000"], ensures: ["len(result) == 2 * len(x)"], loops: [{ loop: "for _, v := range x", keeps: ["len(out) == 2 * turns"] }] }
  - { id: ROOM-6, name: two items for each and no rule about how many, function: calc.Twice, requires: ["len(x) <= 1000"], ensures: ["true"], loops: [{ loop: "for _, v := range x", keeps: ["true"] }] }
  - { id: ROOM-7, name: twice the length of a list too long to show is no length, function: calc.Twice, ensures: ["true"], loops: [{ loop: "for _, v := range x", keeps: ["true"] }] }
  - { id: ROOM-8, name: a list with room and no rule at all, function: calc.Small, ensures: ["true"] }
  - { id: ROOM-9, name: a list with room and a rule about how many, function: calc.Small, ensures: ["len(result) == len(x)"], loops: [{ loop: "for _, v := range x", keeps: ["len(z) == turns"] }] }
  - { id: ROOM-10, name: a list that is filled in place and no rule at all, function: calc.Place, ensures: ["true"] }
  - { id: ROOM-11, name: a list that is filled in place and a rule about how many, function: calc.Place, ensures: ["len(result) <= len(x)", "every(k, 0, len(result), result[k] != 0)"], loops: [{ loop: "for _, v := range x", keeps: ["len(z) <= turns", "every(k, 0, len(z), z[k] != 0)"] }] }
  - { id: ROOM-12, name: a list with room for a loop that counts down, function: calc.Down, ensures: ["true"] }
Y
prove
