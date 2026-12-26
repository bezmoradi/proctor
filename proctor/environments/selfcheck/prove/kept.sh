#!/bin/sh
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/prove/lib.sh
project kept
code <<'G'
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
	for _, v := range x {
		total += v
	}
	return total
}

func Up(n int) (done int) {
	for i := 0; i < n; i++ {
		done++
	}
	return done
}

func Mixed(x []int) (n, seen int) {
	for _, v := range x {
		seen = seen<<1 ^ v | n&v
		n++
	}
	return n, seen
}

func Again(a uint8) (n int) {
	for a != 0 {
		a &= a - 1
		n++
	}
	return n
}
G
rules <<'Y'
  - id: FIND-1
    name: a search in a sorted list of any length finds what is there
    function: calc.Find
    requires: ["sorted(x)"]
    ensures: ["result == -1 || 0 <= result && result < len(x) && x[result] == t", "result != -1 || every(i, 0, len(x), x[i] != t)"]
    loops:
      - { loop: "for lo < hi", keeps: ["0 <= lo && lo <= hi && hi <= len(x)", "every(k, 0, lo, x[k] < t)", "every(k, hi, len(x), x[k] > t)"], decreases: hi - lo }
  - id: FIND-2
    name: Proctor finds the rules about the indexes itself
    function: calc.Find
    requires: ["sorted(x)"]
    ensures: ["result != -1 || every(i, 0, len(x), x[i] != t)"]
    loops:
      - { loop: "for lo < hi", keeps: ["every(k, 0, lo, x[k] < t)", "every(k, hi, len(x), x[k] > t)"], decreases: hi - lo }
  - id: LARGEST-1
    name: the largest item of a list of any length, by the key of the loop
    function: calc.Largest
    requires: ["len(x) > 0"]
    ensures: ["every(k, 0, len(x), x[k] <= m)", "some(k, 0, len(x), x[k] == m)"]
    loops:
      - { loop: "for i, v := range x", keeps: ["every(k, 0, i, x[k] <= m)", "i == 0 || some(k, 0, i, x[k] == m)"] }
  - id: LARGEST-2
    name: the same by turns
    function: calc.Largest
    requires: ["len(x) > 0"]
    ensures: ["every(k, 0, len(x), x[k] <= m)", "some(k, 0, len(x), x[k] == m)"]
    loops:
      - { loop: "for i,v := range  x", keeps: ["every(k, 0, turns, x[k] <= m)", "turns == 0 || some(k, 0, turns, x[k] == m)"] }
  - id: SUM-1
    name: a sum of up to a thousand prices has a limit
    function: calc.Sum
    requires: ["len(x) <= 1000", "every(k, 0, len(x), 0 <= x[k] && x[k] <= 1000000)"]
    ensures: ["0 <= total && total <= len(x) * 1000000"]
    loops:
      - { loop: "for _, v := range x", keeps: ["0 <= total && total <= turns * 1000000"] }
  - id: UP-1
    name: a counting loop needs no decreases
    function: calc.Up
    requires: ["n >= 0"]
    ensures: ["done == n"]
    loops:
      - { loop: "for i := 0; i < n; i++", keeps: ["done == i"] }
  - id: MIXED-1
    name: an operator that doesn't matter for the rule
    function: calc.Mixed
    ensures: ["n == len(x)"]
    loops:
      - { loop: "for _, v := range x", keeps: ["n == turns"] }
  - id: AGAIN-1
    name: a rule at a loop that is followed to its end
    function: calc.Again
    ensures: ["0 <= n && n <= 8"]
    loops:
      - { loop: "for a != 0", keeps: ["n == turns"], decreases: a }
  - id: POSITIVE-1
    name: a mistake is BROKEN with rules at the loop too
    function: calc.Positive
    requires: ["len(x) == 1 && x[0] == -5"]
    ensures: ["some(k, 0, len(x), x[k] == m)"]
    loops:
      - { loop: "for _, v := range x", keeps: ["every(k, 0, turns, x[k] <= m)"] }
Y
prove
