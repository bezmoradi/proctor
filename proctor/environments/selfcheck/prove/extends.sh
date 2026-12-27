#!/bin/sh
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/prove/lib.sh
project extends
code <<'G'
func Fit(x []int, n int) []int {
	if len(x) >= n {
		return x[:n]
	}
	return append(x, make([]int, n-len(x))...)
}

func Extend(x []int, n int) []int { return append(x, (make([]int, n))...) }

func Counted(x []int, n uint64) []int { return append(x, make([]int, n)...) }

func Apart(x []int, n int) []int {
	more := make([]int, n)
	return append(x, more...)
}

func Roomy(x []int, n int) []int { return append(x, make([]int, n, n)...) }

func One(x []int) []int { return append(x, make([]int, 1)...) }
G
rules <<'Y'
  - { id: FIT-1, name: a list made to fit, function: calc.Fit, requires: ["0 <= n && n <= 1000"], ensures: ["len(result) == n", "every(k, 0, n, k < len(x) && result[k] == x[k] || k >= len(x) && result[k] == 0)"] }
  - { id: FIT-2, name: a length that no memory holds, function: calc.Fit, requires: ["n >= 0"], ensures: ["true"] }
  - { id: EXTEND-1, name: a count below zero, function: calc.Extend, requires: ["n < 0"], ensures: ["true"] }
  - { id: EXTEND-2, name: a count that fits only without the items before it, function: calc.Extend, requires: ["n == 35184372088832", "len(x) == 1"], ensures: ["true"] }
  - { id: EXTEND-3, name: a list that is nil stays nil when nothing is added, function: calc.Extend, requires: ["n == 0"], ensures: ["(result == nil) == (x == nil)", "len(result) == len(x)"] }
  - { id: COUNTED-1, name: a count above the largest int, function: calc.Counted, requires: ["n > 9223372036854775807"], ensures: ["true"] }
  - { id: COUNTED-2, name: a large count that is an int, function: calc.Counted, requires: ["n > 4611686018427387903", "n <= 9223372036854775807"], ensures: ["true"] }
  - { id: APART-1, name: a list made in a statement before, function: calc.Apart, requires: ["n > 1000"], ensures: ["true"] }
  - { id: ROOMY-1, name: a list made with a capacity, function: calc.Roomy, requires: ["n > 1000"], ensures: ["true"] }
  - { id: ONE-1, name: one more item, function: calc.One, ensures: ["len(result) == len(x) + 1 && result[len(x)] == 0"] }
Y
prove
echo "== built without optimizations"
(export GOFLAGS=-gcflags=-N; prove)
