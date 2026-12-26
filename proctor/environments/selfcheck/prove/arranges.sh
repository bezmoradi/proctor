#!/bin/sh
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/prove/lib.sh
project arranges
code <<'G'
func Reverse(x []int) {
	for i, j := 0, len(x)-1; i < j; i, j = i+1, j-1 {
		x[i], x[j] = x[j], x[i]
	}
}

func ReverseTwice(x []int) {
	for i := range x {
		x[i], x[len(x)-1-i] = x[len(x)-1-i], x[i]
	}
}

func Positive(x []int) []int {
	var out []int
	for _, v := range x {
		if v > 0 {
			out = append(out, v)
		}
	}
	return out
}

func PositiveOrZero(x []int) []int {
	var out []int
	for _, v := range x {
		if v >= 0 {
			out = append(out, v)
		}
	}
	return out
}

func PositiveInPlace(x []int) []int {
	out := x[:0]
	for _, v := range x {
		if v > 0 {
			out = append(out, v)
		}
	}
	return out
}

func Fill(x []int, v int) {
	for i := range x {
		x[i] = v
	}
}

func FillMost(x []int, v int) {
	for i := 0; i < len(x)-1; i++ {
		x[i] = v
	}
}
G
rules <<'Y'
  - id: FILL-1
    name: a loop writes every item of a list of any length
    function: calc.Fill
    ensures: ["every(k, 0, len(x), after(x)[k] == v)"]
    loops:
      - { loop: "for i := range x", keeps: ["every(k, 0, i, x[k] == v)"] }
  - id: FILL-2
    name: a loop that ends one item early
    function: calc.FillMost
    requires: ["len(x) == 2", "x[0] == 1", "x[1] == 2", "v == 9"]
    ensures: ["every(k, 0, len(x), after(x)[k] == v)"]
  - id: REVERSE-1
    name: a list of any length is turned round
    function: calc.Reverse
    ensures: ["every(k, 0, len(x), after(x)[k] == x[len(x) - 1 - k])"]
    loops:
      - loop: "for i, j := 0, len(x)-1; i < j; i, j = i+1, j-1"
        keeps:
          - "0 <= i && i + j == len(x) - 1 && i <= j + 1"
          - "every(k, 0, i, x[k] == before(x)[len(x) - 1 - k] && x[len(x) - 1 - k] == before(x)[k])"
          - "every(k, i, j + 1, x[k] == before(x)[k])"
        decreases: "j + 1 - i"
  - id: REVERSE-2
    name: a list turned round twice is as it was
    function: calc.ReverseTwice
    requires: ["len(x) == 2", "x[0] == 1", "x[1] == 2"]
    ensures: ["every(k, 0, len(x), after(x)[k] == x[len(x) - 1 - k])"]
  - id: POSITIVE-1
    name: a filter with append keeps only what it may
    function: calc.Positive
    ensures: ["len(result) <= len(x)", "every(k, 0, len(result), result[k] > 0)"]
    loops:
      - { loop: "for _, v := range x", keeps: ["len(out) <= turns", "every(k, 0, len(out), out[k] > 0)"] }
  - id: POSITIVE-2
    name: a filter that lets zero through
    function: calc.PositiveOrZero
    requires: ["len(x) == 2", "x[0] == 0", "x[1] == 1"]
    ensures: ["every(k, 0, len(result), result[k] > 0)"]
  - id: POSITIVE-3
    name: a filter that reuses the list changes it
    function: calc.PositiveInPlace
    requires: ["len(x) == 2", "x[0] == -1", "x[1] == 2"]
    ensures: ["after(x)[0] == x[0]"]
Y
prove
