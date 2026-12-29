#!/bin/sh
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/prove/lib.sh
project large
code <<'G'
func Make(n int) int { return len(make([]byte, n)) }

func Room(n int) int { return cap(make([]int32, 0, n)) }

func Copy(x []int) []int {
	n := len(x)
	out := make([]int, n)
	copy(out, x)
	return out
}

func Grown(x []byte, n int) int { return len(append(x, make([]byte, n)...)) }

func Each(n int) int {
	total := 0
	for i := 0; i < n; i++ {
		total += len(make([]byte, i))
	}
	return total
}

func within(n int) []int { return make([]int, n) }

func Through(n int) int { return len(within(n)) }
G
rules <<'Y'
  - { id: MAKE, name: a size the caller chooses, function: calc.Make, requires: ["0 <= n && n <= 70368744177664"], ensures: ["result == n"] }
  - { id: MAKE-FEW, name: the same with a limit, function: calc.Make, requires: ["0 <= n && n <= 1000"], ensures: ["result == n"] }
  - { id: ROOM, name: room for more than a gigabyte, function: calc.Room, requires: ["0 <= n && n <= 268435457"], ensures: ["result == n"] }
  - { id: ROOM-FEW, name: room for a gigabyte, function: calc.Room, requires: ["0 <= n && n <= 268435456"], ensures: ["result == n"] }
  - { id: COPY, name: no more than the caller has already, function: calc.Copy, ensures: ["len(result) == len(x)"] }
  - { id: GROWN, name: an append of made items, function: calc.Grown, requires: ["0 <= n && n <= 70368744177664"], ensures: ["result == len(x) + n"] }
  - { id: THROUGH, name: a function it calls makes the list, function: calc.Through, requires: ["0 <= n && n <= 3000000000"], ensures: ["result == n"] }
  - id: EACH
    name: a list in each turn
    function: calc.Each
    requires: ["0 <= n && n <= 3000000000"]
    ensures: ["result >= 0"]
    loops: [{ loop: "for i := 0; i < n; i++", keeps: ["0 <= i", "0 <= total && total <= i * 3000000000"], decreases: "n - i" }]
Y
proctor prove 2>&1 | grep -vE "^  compared|^(int and uint|$)"
