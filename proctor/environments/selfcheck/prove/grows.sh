#!/bin/sh
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/prove/lib.sh
project grows
code <<'G'
func Append(x []int, v int) []int { return append(x, v) }

func Drop(x []int, v int) []int {
	x = append(x, v)
	return x[:len(x)-1]
}

func Reuse(x []int, v int) []int { return append(x[:0], v) }

func Renew(x []int, v int) []int { return append(x[:0:0], v) }

func Twice(x []int) (first, second int) {
	start := x[:1]
	a := append(start, 1)
	b := append(start, 2)
	return a[1], b[1]
}

func TwiceFull(x []int) (first, second int) {
	start := x[:1:1]
	a := append(start, 1)
	b := append(start, 2)
	return a[1], b[1]
}

func Join(x, y []int) []int { return append(x, y...) }

func JoinTurned(x, y []int) []int { return append(y, x...) }

func Three(v int) []int {
	var out []int
	out = append(out, v, 2)
	out = append(out, 3)
	return out
}

func Spots(n int) (first, second, third []int) {
	x := append([]int(nil), n, n, n, n, n)
	w := append([]int(nil), n, n, n)
	y := append(x, 1)
	_ = append(x, 2)
	return y, append(w, 4), append(w, 4)
}

func Fits(x []int, v int) bool { return cap(append(x[:0:0], v)) >= 1 }

func Small(x []int, v int) bool { return cap(append(x[:0:0], v)) <= 1000000 }
G
rules <<'Y'
  - { id: APPEND-1, name: an item is added to a list of any length, function: calc.Append, ensures: ["len(result) == len(x) + 1 && result[len(x)] == v", "every(k, 0, len(x), result[k] == x[k] && after(x)[k] == x[k])"] }
  - { id: APPEND-2, name: the new item is forgotten, function: calc.Drop, requires: ["len(x) == 1", "x[0] == 1", "v == 2"], ensures: ["len(result) == len(x) + 1"] }
  - { id: REUSE-1, name: within the room the item lands in the list of the caller, function: calc.Reuse, requires: ["len(x) > 0"], ensures: ["after(x)[0] == v", "!apart(result, x)", "every(k, 1, len(x), after(x)[k] == x[k])"] }
  - { id: REUSE-2, name: the list of the caller stays, function: calc.Reuse, requires: ["len(x) == 2", "x[0] == 1", "x[1] == 2", "v == 9"], ensures: ["after(x)[0] == x[0]"] }
  - { id: RENEW-1, name: beyond the room the item lands in new memory, function: calc.Renew, ensures: ["result[0] == v", "apart(result, x)", "every(k, 0, len(x), after(x)[k] == x[k])"] }
  - { id: TWICE-1, name: two lists that grew within the room share the item, function: calc.Twice, requires: ["len(x) == 2", "x[0] == 5", "x[1] == 6"], ensures: ["first == 1"] }
  - { id: TWICE-2, name: two lists that grew beyond the room have their own, function: calc.TwiceFull, requires: ["len(x) > 0"], ensures: ["first == 1 && second == 2", "every(k, 0, len(x), after(x)[k] == x[k])"] }
  - { id: JOIN-1, name: a list of any length behind another, function: calc.Join, ensures: ["len(result) == len(x) + len(y)", "every(k, 0, len(x), result[k] == x[k])", "every(k, 0, len(y), result[len(x) + k] == y[k])"] }
  - { id: JOIN-2, name: the wrong list comes first, function: calc.JoinTurned, requires: ["len(x) == 1", "len(y) == 1", "x[0] == 1", "y[0] == 2", "apart(x, y)"], ensures: ["result[0] == x[0]"] }
  - { id: THREE-1, name: a list that starts as nil, function: calc.Three, ensures: ["len(result) == 3 && result[0] == v && result[1] == 2 && result[2] == 3"] }
  - { id: ROOM-1, name: the new capacity is enough, function: calc.Fits, ensures: ["result"] }
Y
prove
rules <<'Y'
  - { id: ROOM-2, name: how much more it is Go does not promise, function: calc.Small, ensures: ["result"] }
  - { id: SPOTS-1, name: whether two lists share memory depends on the room Go chose, function: calc.Spots, ensures: ["apart(second, third)"] }
Y
prove | sed 's/^  why: .*/  why: REASON/'
