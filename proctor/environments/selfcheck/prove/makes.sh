#!/bin/sh
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/prove/lib.sh
project makes
code <<'G'
func Make(n, m int) []int { return make([]int, n, m) }

func Zeros(n int) []int { return make([]int, n) }

func Copy(dst, src []int) int { return copy(dst, src) }

func Shift(x []int) { copy(x[1:], x) }

func ShiftUp(x []int) {
	for i := 1; i < len(x); i++ {
		x[i] = x[i-1]
	}
}

func Clear(x []int) { clear(x) }

func ClearRest(x []int) { clear(x[1:]) }

func Literal(a int) []int { return []int{a, 2: 5, 7} }

func Short(a int) []int { return []int{a, 1: 5} }

func Clone(x []int) []int {
	out := make([]int, len(x))
	copy(out, x)
	return out
}

func CloneNone(x []int) []int {
	out := make([]int, 0, len(x))
	copy(out, x)
	return out
}

func CloneBehind(x []int) []int {
	out := make([]int, len(x))
	return append(out, x...)
}
G
rules <<'Y'
  - { id: MAKE-1, name: a new list holds zeros, function: calc.Make, requires: ["0 <= n && n <= m && m <= 1000"], ensures: ["result != nil && len(result) == n", "every(k, 0, n, result[k] == 0)"] }
  - { id: MAKE-2, name: a length below zero panics, function: calc.Make, requires: ["n == -1", "m == 4"], ensures: ["true"] }
  - { id: MAKE-3, name: a capacity below the length panics, function: calc.Make, requires: ["n == 3", "m == 2"], ensures: ["true"] }
  - { id: MAKE-4, name: a list too long for the memory panics, function: calc.Zeros, requires: ["n == 1152921504606846976"], ensures: ["true"] }
  - { id: COPY-1, name: the shorter list decides and an overlap is no matter, function: calc.Copy, ensures: ["result <= len(dst) && result <= len(src) && (result == len(dst) || result == len(src))", "every(k, 0, result, after(dst)[k] == src[k])", "every(k, result, len(dst), after(dst)[k] == dst[k])"] }
  - { id: COPY-2, name: everything is copied, function: calc.Copy, requires: ["len(dst) == 1", "len(src) == 2", "dst[0] == 0", "src[0] == 1", "src[1] == 2", "apart(dst, src)"], ensures: ["result == len(src)"] }
  - { id: COPY-3, name: the source stays, function: calc.Copy, requires: ["len(dst) == 2", "len(src) == 2", "dst[0] == 1", "dst[1] == 2", "src[0] == 2", "src[1] == 3", "!apart(dst, src)"], ensures: ["after(src)[0] == src[0]"] }
  - { id: SHIFT-1, name: every item moves up by one, function: calc.Shift, requires: ["len(x) > 0"], ensures: ["after(x)[0] == x[0]", "every(k, 1, len(x), after(x)[k] == x[k - 1])"] }
  - { id: SHIFT-2, name: an empty list has no rest, function: calc.Shift, requires: ["len(x) == 0", "x != nil"], ensures: ["true"] }
  - { id: SHIFT-3, name: a shift from the front spreads the first item, function: calc.ShiftUp, requires: ["len(x) == 3", "x[0] == 1", "x[1] == 2", "x[2] == 3"], ensures: ["after(x)[2] == x[1]"] }
  - { id: CLEAR-1, name: a list of any length is cleared, function: calc.Clear, ensures: ["len(after(x)) == len(x)", "every(k, 0, len(x), after(x)[k] == 0)"] }
  - { id: CLEAR-2, name: the first item is left out, function: calc.ClearRest, requires: ["len(x) == 2", "x[0] == 1", "x[1] == 2"], ensures: ["after(x)[0] == 0"] }
  - { id: LITERAL-1, name: a list written out with an index, function: calc.Literal, ensures: ["len(result) == 4 && result[0] == a && result[1] == 0 && result[2] == 5 && result[3] == 7"] }
  - { id: LITERAL-2, name: a list written out with the wrong index, function: calc.Short, requires: ["a == 4"], ensures: ["len(result) == 3"] }
  - { id: CLONE-1, name: a copy has memory of its own, function: calc.Clone, ensures: ["len(result) == len(x) && apart(result, x)", "every(k, 0, len(x), result[k] == x[k])"] }
  - { id: CLONE-2, name: a copy into a list without items copies none, function: calc.CloneNone, requires: ["len(x) == 1", "x[0] == 7"], ensures: ["len(result) == len(x)"] }
  - { id: CLONE-3, name: a copy behind the zeros, function: calc.CloneBehind, requires: ["len(x) == 1", "x[0] == 7"], ensures: ["result[0] == x[0]"] }
Y
prove
