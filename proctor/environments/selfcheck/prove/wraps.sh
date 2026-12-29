#!/bin/sh
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/prove/lib.sh
project wraps
code <<'G'
type Cents int32

func Add(a, b int) int { return a + b }

func Middle(lo, hi int) int { return (lo + hi) / 2 }

func Between(lo, hi int) int { return lo + (hi-lo)/2 }

func Tenfold(n int8) int8 { return n * 10 }

func Minus(n int16) int16 { return -n }

func Less(a, b uint8) uint8 { return a - b }

func Quo(a, b int8) int8 { return a / b }

func Wide(a, b int8) int { return int(a)*int(b) + 1 }

func Next(n Cents) Cents {
	n++
	return n
}

func Guarded(n int8) bool { return n < 60 && n*2 > 10 }

func Unguarded(n int8) bool { return n > 60 && n*2 > 10 }

func add(a, b int) int { return a + b }

func Through(a int) int { return add(a, 1) }

func Sum(x []int8) int8 {
	total := int8(0)
	for _, n := range x {
		total += n
	}
	return total
}

func Count(n int) int {
	c := 0
	for i := 0; i < n; i++ {
		c += 2
	}
	return c
}

func Shift(n int8) int8 { return int8(int(n) << 1) }
G
rules <<'Y'
  - { id: ADD, name: a sum, function: calc.Add, ensures: ["noOverflow()"] }
  - { id: ADD-FEW, name: a sum in range, function: calc.Add, requires: ["0 <= a && a <= 1000", "0 <= b && b <= 1000"], ensures: ["noOverflow()", "result == a + b"] }
  - { id: MIDDLE, name: a right result does not hide it, function: calc.Middle, requires: ["0 <= lo", "lo <= hi"], ensures: ["noOverflow()"] }
  - { id: BETWEEN, name: the usual cure, function: calc.Between, requires: ["0 <= lo", "lo <= hi"], ensures: ["noOverflow()", "lo <= result && result <= hi"] }
  - { id: TENFOLD, name: times a number written out, function: calc.Tenfold, requires: ["n >= -12", "n <= 13"], ensures: ["noOverflow()"] }
  - { id: TENFOLD-FEW, name: times a number in range, function: calc.Tenfold, requires: ["n >= -12", "n <= 12"], ensures: ["noOverflow()"] }
  - { id: MINUS, name: the smallest number has no opposite, function: calc.Minus, ensures: ["noOverflow()"] }
  - { id: LESS, name: below zero, function: calc.Less, ensures: ["noOverflow()"] }
  - { id: QUO, name: the smallest number by -1, function: calc.Quo, requires: ["b != 0"], ensures: ["noOverflow()"] }
  - { id: WIDE, name: a wider type, function: calc.Wide, ensures: ["noOverflow()"] }
  - { id: NEXT, name: one more of a named type, function: calc.Next, ensures: ["noOverflow()"] }
  - { id: GUARDED, name: the left side keeps it out, function: calc.Guarded, requires: ["n >= 0"], ensures: ["noOverflow()"] }
  - { id: UNGUARDED, name: the right side of a condition, function: calc.Unguarded, ensures: ["noOverflow()"] }
  - { id: THROUGH, name: in a function it calls, function: calc.Through, ensures: ["noOverflow()"] }
  - { id: SUM, name: in a loop, function: calc.Sum, requires: ["len(x) <= 3"], ensures: ["noOverflow()"] }
  - { id: COUNT, name: in a loop of any length, function: calc.Count, requires: ["n >= 0", "n <= 1000000"], ensures: ["noOverflow()", "result == 2 * n"], loops: [{ loop: "for i := 0; i < n; i++", keeps: ["c == 2 * i", "i <= n", "i >= 0"] }] }
  - { id: SHIFT, name: a shift and a conversion are left out, function: calc.Shift, ensures: ["noOverflow()"] }
  - { id: REQUIRED, name: not a promise, function: calc.Add, requires: ["noOverflow()"], ensures: ["true"] }
  - { id: PART, name: a part of a rule, function: calc.Add, ensures: ["noOverflow() || a > b"] }
Y
prove
