#!/bin/sh
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/prove/lib.sh
project search
code <<'G'
func Largest(x []int) (m int) {
	for i, v := range x {
		if i == 0 || v > m {
			m = v
		}
	}
	return m
}

func Positive(x []int) (m int) {
	for _, v := range x {
		if v > m {
			m = v
		}
	}
	return m
}

func Sum(x []int) (total int) {
	for i := 0; i < len(x); i++ {
		total += x[i]
	}
	return total
}

func Find(x []int, t int) int {
	lo, hi := 0, len(x)
	for lo < hi {
		mid := lo + (hi-lo)/2
		if x[mid] == t {
			return mid
		}
		if x[mid] < t {
			lo = mid + 1
		} else {
			hi = mid
		}
	}
	return -1
}

func Skips(x []int, t int) int {
	lo, hi := 0, len(x)
	for lo < hi {
		mid := lo + (hi-lo)/2
		if x[mid] == t {
			return mid
		}
		if x[mid] < t {
			lo = mid + 1
		} else {
			hi = mid - 1
		}
	}
	return -1
}

func Fourth(x []int) int {
	if len(x) > 3 && x[3] == 42 {
		return 1
	}
	return 0
}
G
rules <<'Y'
  - { id: LARGEST-1, name: the largest of up to three items, function: calc.Largest, requires: ["len(x) <= 3"], ensures: ["every(i, 0, len(x), x[i] <= m)", "len(x) == 0 || some(i, 0, len(x), x[i] == m)"] }
  - { id: LARGEST-2, name: a list without a limit needs a rule at the loop, function: calc.Largest, ensures: ["every(i, 0, len(x), x[i] <= m)"] }
  - { id: POSITIVE-1, name: an item is the largest one, function: calc.Positive, requires: ["len(x) == 1", "x[0] == -5"], ensures: ["len(x) == 0 || some(i, 0, len(x), x[i] == m)"] }
  - { id: SUM-1, name: a sum wraps, function: calc.Sum, requires: ["len(x) == 2", "x[0] == 1", "x[1] == 9223372036854775807"], ensures: ["total >= 0"] }
  - { id: FIND-1, name: a search in up to three items finds what is there, function: calc.Find, requires: ["len(x) <= 3", "sorted(x)"], ensures: ["result == -1 || 0 <= result && result < len(x) && x[result] == t", "result != -1 || every(i, 0, len(x), x[i] != t)"] }
  - { id: FOURTH-1, name: only the longest list breaks it, function: calc.Fourth, requires: ["len(x) <= 4", "len(x) < 4 || x[0] == 77777 * 3 && x[1] == 1 && x[2] == 2"], ensures: ["result == 0"] }
Y
prove | stateless
rules <<'Y'
  - { id: SKIPS-1, name: a search finds what is there, function: calc.Skips, requires: ["sorted(x)"], ensures: ["result != -1 || every(i, 0, len(x), x[i] != t)"] }
Y
prove | sed -E '/^  (with|gives):/s/([[ ])[0-9]([],]|$)/\1DIGIT\2/g'
