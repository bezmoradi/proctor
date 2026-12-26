#!/bin/sh
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/prove/lib.sh
project sorts
code <<'G'
func Sort(x []int) {
	for i := range x {
		for j := i; j > 0 && x[j] < x[j-1]; j-- {
			x[j], x[j-1] = x[j-1], x[j]
		}
	}
}

func SortMost(x []int) {
	for i := range x {
		for j := i; j > 1 && x[j] < x[j-1]; j-- {
			x[j], x[j-1] = x[j-1], x[j]
		}
	}
}

func SortLosing(x []int) {
	for i := range x {
		for j := i; j > 0 && x[j] < x[j-1]; j-- {
			x[j] = x[j-1]
		}
	}
}

func Unique(x []int) []int {
	if len(x) == 0 {
		return x
	}
	n := 1
	for i := 1; i < len(x); i++ {
		if x[i] != x[n-1] {
			x[n] = x[i]
			n++
		}
	}
	return x[:n]
}

func UniqueLosing(x []int) []int {
	if len(x) == 0 {
		return x
	}
	n := 1
	for i := 1; i < len(x); i++ {
		if x[i] != x[n] {
			x[n] = x[i]
			n++
		}
	}
	return x[:n]
}
G
rules <<'Y'
  - id: SORT-1
    name: an insertion sort of a list of any length
    function: calc.Sort
    ensures: ["sorted(after(x))", "sameItems(after(x), x)"]
    loops:
      - loop: "for i := range x"
        keeps: ["sorted(x[:i])", "sameItems(x, before(x))"]
      - loop: "for j := i; j > 0 && x[j] < x[j-1]; j--"
        keeps: ["0 <= j && j <= i", "every(a, 0, i + 1, every(b, a + 1, i + 1, b == j || x[a] <= x[b]))", "sameItems(x, before(x))"]
        decreases: "j"
  - id: SORT-2
    name: a sort that never moves an item to the front
    function: calc.SortMost
    requires: ["len(x) == 2", "x[0] == 1", "x[1] == 0"]
    ensures: ["sorted(after(x))"]
  - id: SORT-3
    name: a sort that writes one half of the swap
    function: calc.SortLosing
    requires: ["len(x) == 2", "x[0] == 1", "x[1] == 0"]
    ensures: ["sameItems(after(x), x)"]
  - id: UNIQUE-1
    name: a sorted list of any length loses its duplicates in place
    function: calc.Unique
    requires: ["sorted(x)"]
    ensures:
      - "every(a, 0, len(result), every(b, a + 1, len(result), result[a] < result[b]))"
      - "every(k, 0, len(x), some(m, 0, len(result), result[m] == x[k]))"
      - "every(m, 0, len(result), some(k, 0, len(x), result[m] == x[k]))"
    loops:
      - loop: "for i := 1; i < len(x); i++"
        keeps:
          - "1 <= n && n <= i && i <= len(x)"
          - "every(a, 0, n, every(b, a + 1, n, x[a] < x[b]))"
          - "every(k, i, len(x), x[k] == before(x)[k])"
          - "x[n - 1] == before(x)[i - 1]"
          - "every(k, 0, i, some(m, 0, n, x[m] == before(x)[k]))"
          - "every(m, 0, n, some(k, 0, i, x[m] == before(x)[k]))"
  - id: UNIQUE-2
    name: an item is compared with the wrong one and lost
    function: calc.UniqueLosing
    requires: ["len(x) == 2", "x[0] == 1", "x[1] == 2"]
    ensures: ["len(result) == 2"]
Y
prove
