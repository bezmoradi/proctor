#!/bin/sh
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/prove/lib.sh
project calls
mkdir -p calc/money
cat >calc/money/money.go <<'G'
package money

const most = 100

func Cap(amount int8) int8 {
	if amount > most {
		return most
	}
	return amount
}

func Share(total, parts int8) int8 {
	return total / parts
}
G
code <<'G'
import (
	"math/bits"

	"example.invalid/calc/calc/money"
)

func minus(a, b int8) int8 { return a - b }

func sign(a int8) int8 {
	if a < 0 {
		return -1
	}
	if a == 0 {
		return 0
	}
	a = 1
	return a
}

func check(a int8) bool {
	if a == 13 {
		panic("thirteen")
	}
	return a > 0
}

func Difference(b, a int8) int8 { return minus(a, b) }

func Sign(a int8) int8 {
	s := sign(a)
	return s + a - a
}

func Guarded(a int8) bool { return a != 13 && check(a) }

func Either(a int8) bool { return a < 100 || check(a-87) }

func Capped(a int8) int8 { return money.Cap(a) }

func Shared(a, b int8) int8 { return money.Share(money.Cap(a), b) }

func Twice(a int8) int8 { return minus(minus(a, 1), minus(1, a)) }

func Open(a, b int8) bool { return 10/b == 1 == check(a) }

func Fact(n int8) int8 {
	if n < 2 {
		return 1
	}
	return n * Fact(n-1)
}

func even(n uint8) bool { return n == 0 || odd(n-1) }

func odd(n uint8) bool { return n != 0 && even(n-1) }

func Even(n uint8) bool { return even(n) }

func Outer(a uint8) int { return bits.Len8(a) }

func Valued(a int8) int8 {
	return table[0](a)
}

var table = []func(int8) int8{sign}

func d0(a int8) int8 { return a + 1 }
func d1(a int8) int8 { return d0(d0(d0(d0(a)))) }
func d2(a int8) int8 { return d1(d1(d1(d1(a)))) }
func d3(a int8) int8 { return d2(d2(d2(d2(a)))) }
func d4(a int8) int8 { return d3(d3(d3(d3(a)))) }
func d5(a int8) int8 { return d4(d4(d4(d4(a)))) }
func d6(a int8) int8 { return d5(d5(d5(d5(a)))) }
func d7(a int8) int8 { return d6(d6(d6(d6(a)))) }

func Deep(a int8) int8 { return d7(a) }
G
rules <<'Y'
  - { id: DIFFERENCE-1, name: each value goes to its parameter, function: calc.Difference, requires: ["a >= 0", "b >= 0"], ensures: ["result == a - b"] }
  - { id: DIFFERENCE-2, name: the values change places, function: calc.Difference, requires: ["a == 5", "b == 3"], ensures: ["result == b - a"] }
  - { id: SIGN-1, name: an early return ends only the called function, function: calc.Sign, ensures: ["(result == -1) == (a < 0)", "(result == 0) == (a == 0)", "(result == 1) == (a > 0)"] }
  - { id: GUARDED-1, name: a call after && happens only when the left side is true, function: calc.Guarded, ensures: ["result == (a > 0 && a != 13)"] }
  - { id: EITHER-2, name: a panic of a called function is one of the function, function: calc.Either, requires: ["a == 100"], ensures: ["true"] }
  - { id: CAPPED-1, name: a function of another package counts, function: calc.Capped, ensures: ["result <= 100", "a > 100 || result == a"] }
  - { id: SHARED-1, name: a function of another package divides by zero, function: calc.Shared, requires: ["b == 0", "a == 1"], ensures: ["true"] }
  - { id: TWICE-1, name: a function called three times, function: calc.Twice, requires: ["a >= -60", "a <= 60"], ensures: ["result == 2 * a - 2"] }
  - { id: OPEN, name: Go leaves open which panic comes first, function: calc.Open, ensures: ["true"] }
  - { id: FACT, name: a function that calls itself, function: calc.Fact, ensures: ["true"] }
  - { id: EVEN, name: two functions that call each other, function: calc.Even, ensures: ["true"] }
  - { id: OUTER, name: a function of another module, function: calc.Outer, ensures: ["true"] }
  - { id: VALUED, name: a function in a variable, function: calc.Valued, ensures: ["true"] }
  - { id: DEEP, name: a tree of calls that grows too large, function: calc.Deep, ensures: ["true"] }
Y
prove
