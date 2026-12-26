#!/bin/sh
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/prove/planting.sh
project capacities
planting
mkdir calc/far
printf 'package far\n\nfunc Six(n int64) bool {\n\ty := append([]int64(nil), n, n, n, n, n)\n\treturn cap(y) == 6\n}\n' >calc/far/far.go
code <<'G'
import "example.invalid/calc/calc/far"

func Far(n int64) bool { return far.Six(n) }

func Second(n int8) (r int8) {
	y := append([]int8(nil), n)
	if cap(y) > 1 {
		r = y[:2][1]
	}
	return r
}

func Wide(n int8) bool {
	var y []int8
	y = append(y, n)
	return cap(y) >= 20
}

func Bytes(text string) (r byte) {
	y := []byte(text)
	if cap(y) > len(y) {
		r = y[:len(y)+1][len(y)]
	}
	return r
}

func Fork(n int8) int8 {
	y := append([]int8(nil), n)
	a := append(y, 5)
	b := append(y, 6)
	return a[1] + b[1] - 6
}

func Add(x []int8) []int8 { return append(x, 7) }
G
differs no-difference '' <<'Y'
  - { id: SECOND-1, name: the room behind a new item is zero, function: calc.Second, ensures: ["r == 0"] }
  - { id: WIDE-1, name: what the room is Go does not promise, function: calc.Wide, ensures: ["result || !result"] }
  - { id: BYTES-1, name: the room behind the bytes of a text is zero, function: calc.Bytes, ensures: ["r == 0"] }
  - { id: FAR-1, name: a room picked in another package isn't seen, function: calc.Far, ensures: ["result || !result"] }
  - { id: FORK-1, name: two lists share the second item or not, function: calc.Fork, ensures: ["result == 5 || result == 6"] }
Y
differs what-no-room-gives 's/append(y, 6)/append(y, 9)/' <<'Y'
  - { id: FORK-1, name: two lists share the second item or not, function: calc.Fork, ensures: ["result == 5 || result == 6"] }
Y
differs what-another-room-gives 's/append(y, 6)/append(y[:1:1], 6)/' <<'Y'
  - { id: FORK-1, name: two lists share the second item or not, function: calc.Fork, ensures: ["result == 5 || result == 6"] }
Y
differs only-the-room-differs 's/append(x, 7)/append(x[:len(x):len(x)], 7)/' <<'Y'
  - { id: ADD-1, name: a new list with the same items, function: calc.Add, ensures: ["len(result) == len(x) + 1"] }
Y
