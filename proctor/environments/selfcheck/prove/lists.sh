#!/bin/sh
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/prove/lib.sh
project lists
code <<'G'
func First(x []int) int {
	if len(x) == 0 {
		return 0
	}
	return x[0]
}

func Behind(x []int) int { return x[len(x)] }

func At(x []int, i uint64) int { return x[i] }

func Middle(x []int, from, to int) []int { return x[from:to] }

func Second(x []int) int { return x[1:][0] }

func IsNil(x []int) bool { return x == nil }

func IsEmpty(x []int) bool { return len(x) == 0 }

func None(n int8) []int { return nil }

func Cut(x []int) []int { return x[:0] }

func Same(x, y []int) bool { return x[0] == y[0] }

func Last(x []int8) int8 {
	for len(x) > 1 {
		x = x[1:]
	}
	return x[0]
}

func Whole(x []int) []int { return x }

func Three(x []int) int { return len(x[:3]) }
G
rules <<'Y'
  - { id: FIRST-1, name: the first item of a list of any length, function: calc.First, ensures: ["len(x) == 0 || result == x[0]", "len(x) != 0 || result == 0"] }
  - { id: BEHIND-1, name: an index behind the end panics, function: calc.Behind, requires: ["len(x) == 1", "x[0] == 7"], ensures: ["true"] }
  - { id: AT-1, name: an index inside is fine, function: calc.At, requires: ["i < len(x)"], ensures: ["result == x[i]"] }
  - { id: AT-2, name: a large index isn't a negative one, function: calc.At, requires: ["len(x) == 1", "x[0] == 7", "i == 18446744073709551615"], ensures: ["true"] }
  - { id: MIDDLE-1, name: a slice of a list of any length, function: calc.Middle, requires: ["0 <= from && from <= to && to <= len(x)"], ensures: ["len(result) == to - from", "every(i, 0, len(result), result[i] == x[from + i])"] }
  - { id: MIDDLE-2, name: a slice that ends before it starts panics, function: calc.Middle, requires: ["len(x) == 2", "x[0] == 7", "x[1] == 8", "from == 2", "to == 1"], ensures: ["true"] }
  - { id: MIDDLE-3, name: a slice leaves the first item out, function: calc.Middle, requires: ["len(x) == 2", "x[0] == 7", "x[1] == 8", "from == 1", "to == 2"], ensures: ["result[0] == x[0]"] }
  - { id: SECOND-1, name: an item of a slice, function: calc.Second, requires: ["len(x) > 1"], ensures: ["result == x[1]"] }
  - { id: NIL-1, name: nil is told from an empty list, function: calc.IsNil, ensures: ["result == (x == nil)"] }
  - { id: EMPTY-1, name: an empty list isn't nil, function: calc.IsEmpty, requires: ["len(x) == 0", "x != nil"], ensures: ["result == (x == nil)"] }
  - { id: EMPTY-2, name: nil is empty, function: calc.IsEmpty, requires: ["x == nil"], ensures: ["!result"] }
  - { id: NONE-1, name: nil as a result, function: calc.None, ensures: ["result == nil", "len(result) == 0"] }
  - { id: CUT-1, name: an empty slice of nil is nil and any other isn't, function: calc.Cut, ensures: ["(result == nil) == (x == nil)", "len(result) == 0"] }
  - { id: CUT-2, name: an empty slice is nil, function: calc.Cut, requires: ["len(x) == 1", "x[0] == 7"], ensures: ["result == nil"] }
  - { id: SAME-1, name: two lists share an item, function: calc.Same, requires: ["len(x) == 2", "len(y) == 2", "x[0] == 1", "x[1] == 2", "y[0] == 2", "y[1] == 3", "!apart(x, y)"], ensures: ["result"] }
  - { id: SAME-2, name: the second list starts first, function: calc.Same, requires: ["len(x) == 2", "len(y) == 2", "x[0] == 2", "x[1] == 3", "y[0] == 1", "y[1] == 2", "!apart(x, y)"], ensures: ["result"] }
  - { id: SAME-3, name: two lists that are apart, function: calc.Same, requires: ["len(x) == 1", "len(y) == 1", "x[0] == 1", "y[0] == 2", "apart(x, y)"], ensures: ["result"] }
  - { id: LAST-1, name: a parameter set anew leaves the list of the caller, function: calc.Last, requires: ["0 < len(x) && len(x) <= 3"], ensures: ["result == x[len(x) - 1]", "len(after(x)) == len(x)"] }
  - { id: WHOLE-1, name: a result shares the list it came from, function: calc.Whole, requires: ["len(x) <= 3"], ensures: ["sameItems(result, x)", "len(x) == 0 || !apart(result, x)"] }
  - { id: WHOLE-2, name: a result is a list of its own, function: calc.Whole, requires: ["len(x) == 1", "x[0] == 7"], ensures: ["apart(result, x)"] }
  - { id: THREE-1, name: a slice past the spare items panics, function: calc.Three, requires: ["len(x) == 2", "x[0] == 7", "x[1] == 8"], ensures: ["false"] }
Y
prove
