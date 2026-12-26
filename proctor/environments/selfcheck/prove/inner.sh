#!/bin/sh
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/prove/lib.sh
project inner
code <<'G'
func Repeats(x []int) bool {
	for i := range x {
		for j := i + 1; j < len(x); j++ {
			if x[i] == x[j] {
				return true
			}
		}
	}
	return false
}

func Grid(rows, cols int) (total int) {
	for i := 0; i < rows; i++ {
		for range cols {
			total++
		}
	}
	return total
}

func Both(a, b []string) []string {
	var out []string
	for _, x := range a {
		for _, y := range b {
			if x == y {
				out = append(out, x)
			}
		}
	}
	return out
}
G
rules <<'Y'
  - id: REPEATS-1
    name: two equal items are found in a list of any length
    function: calc.Repeats
    ensures: ["!result || some(a, 0, len(x), some(b, a + 1, len(x), x[a] == x[b]))", "result || every(a, 0, len(x), every(b, a + 1, len(x), x[a] != x[b]))"]
    loops:
      - { loop: "for i := range x", keeps: ["every(a, 0, i, every(b, a + 1, len(x), x[a] != x[b]))"] }
      - { loop: "for j := i + 1; j < len(x); j++", keeps: ["every(b, i + 1, j, x[i] != x[b])"] }
  - id: REPEATS-2
    name: without the rule at the inner loop the outer one isn't kept
    function: calc.Repeats
    ensures: ["result || every(a, 0, len(x), every(b, a + 1, len(x), x[a] != x[b]))"]
    loops:
      - { loop: "for i := range x", keeps: ["every(a, 0, i, every(b, a + 1, len(x), x[a] != x[b]))"] }
  - id: GRID-1
    name: rows of seven
    function: calc.Grid
    requires: ["0 <= rows && rows <= 1000", "cols == 7"]
    ensures: ["total == 7 * rows"]
    loops:
      - { loop: "for i := 0; i < rows; i++", keeps: ["total == 7 * i"] }
      - { loop: "for range cols", keeps: ["total == 7 * i + turns"] }
  - id: BOTH-1
    name: a text that is twice in the second list is kept twice
    function: calc.Both
    requires: ["len(a) <= 2", "len(b) <= 2"]
    ensures: ["len(result) <= len(a)"]
Y
prove | stateless
