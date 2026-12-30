#!/bin/sh
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/prove/lib.sh
project divide
code <<'G'
func Quo(a, b int64) int64 { return a / b }

func Rem(a, b int64) int64 { return a % b }

func Quo8(a, b int8) int8 { return a / b }

func Tenth(n int16) int16 { return n / 10 }

func Even(n int) bool { return n&1 == 0 }

func Pages(items, size uint32) uint32 {
	n := items / size
	if items%size != 0 {
		n++
	}
	return n
}

func Middle(x []int) int { return x[len(x)/2] }

func Floor(a, b int16) int16 {
	q := a / b
	if a%b != 0 && a < 0 {
		q--
	}
	return q
}

func Mixed(a int32, b uint8) int { return int(a) / int(b) }
G
rules <<'Y'
  - { id: QUO, name: the smallest number by -1 does not wrap in a rule, function: calc.Quo, requires: ["b != 0"], ensures: ["result == a / b"] }
  - { id: QUO-KEPT, name: without that input it holds, function: calc.Quo, requires: ["b != 0", "b != -1 || a > -9223372036854775808"], ensures: ["result == a / b"] }
  - { id: QUO-8, name: the wrapped value beside the exact one, function: calc.Quo8, requires: ["b != 0"], ensures: ["result == a / b || a / b == 128"] }
  - { id: REM, name: a rest never wraps, function: calc.Rem, requires: ["b != 0"], ensures: ["result == a % b"] }
  - { id: TENTH, name: a rule cuts toward zero, function: calc.Tenth, ensures: ["result == n / 10", "n - result * 10 == n % 10"] }
  - { id: TENTH-DOWN, name: a rule that expects rounding down, function: calc.Tenth, requires: ["n > -20"], ensures: ["result * 10 <= n"] }
  - { id: EVEN, name: a rest in a rule about bits, function: calc.Even, ensures: ["result == (n % 2 == 0)"] }
  - { id: PAGES, name: enough pages, function: calc.Pages, requires: ["items <= 200", "size > 0", "size <= 20"], ensures: ["result == (items + size - 1) / size"] }
  - { id: MIDDLE, name: an item in the middle, function: calc.Middle, requires: ["len(x) > 0"], ensures: ["result == x[len(x) / 2]"] }
  - { id: FLOOR, name: rounding down, function: calc.Floor, requires: ["b > 0"], ensures: ["result == a / b || a < 0 && a % b != 0 && result == a / b - 1"] }
  - { id: MIXED, name: numbers of two types, function: calc.Mixed, requires: ["b > 0", "a >= 0", "a <= 1000"], ensures: ["result == a / b"] }
Y
prove
