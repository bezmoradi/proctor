#!/bin/sh
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/prove/lib.sh
project writes
code <<'G'
type point struct{ X, Y int8 }

func Set(x []int, i, v int) { x[i] = v }

func SetNext(x []int, i, v int) { x[i+1] = v }

func Move(x []point, i int) {
	x[i].X += 2
	x[i].Y++
}

func MoveTwice(x []point, i int) {
	x[i].X += 2
	x[i].X++
}

func Swap(x []int, i, j int) { x[i], x[j] = x[j], x[i] }

func SwapSlowly(x []int, i, j int) {
	x[i] = x[j]
	x[j] = x[i]
}

func Both(x, y []int) {
	x[0] = 1
	y[0] = 2
}

func Give(x []point, p point) { x[0] = p }

func Old(x []point) point {
	p := x[0]
	x[0].X = 9
	return p
}

func New(x []point) point {
	x[0].X = 9
	return x[0]
}

func Step(x []int, i int) int {
	i, x[i] = i+1, 5
	return i
}
G
rules <<'Y'
  - { id: SET-1, name: one item is set and the others stay, function: calc.Set, requires: ["0 <= i && i < len(x)"], ensures: ["after(x)[i] == v", "len(after(x)) == len(x)", "every(k, 0, len(x), k == i || after(x)[k] == x[k])"] }
  - { id: SET-2, name: the next item is set, function: calc.SetNext, requires: ["len(x) == 3", "x[0] == 1", "x[1] == 2", "x[2] == 3", "i == 0", "v == 9"], ensures: ["after(x)[i] == v"] }
  - { id: SET-3, name: a write behind the end panics, function: calc.Set, requires: ["len(x) == 1", "x[0] == 7", "i == 1", "v == 9"], ensures: ["true"] }
  - { id: MOVE-1, name: fields of an item are changed, function: calc.Move, requires: ["0 <= i && i < len(x)", "x[i].X <= 125 && x[i].Y < 127"], ensures: ["after(x)[i].X == x[i].X + 2 && after(x)[i].Y == x[i].Y + 1", "every(k, 0, len(x), k == i || after(x)[k].X == x[k].X && after(x)[k].Y == x[k].Y)"] }
  - { id: MOVE-2, name: the same field is changed twice, function: calc.MoveTwice, requires: ["len(x) == 1", "x[0].X == 1", "x[0].Y == 2", "i == 0"], ensures: ["after(x)[i].Y == x[i].Y + 1"] }
  - { id: MOVE-3, name: a field wraps at its width, function: calc.Move, requires: ["len(x) == 1", "x[0].X == 127", "x[0].Y == 2", "i == 0"], ensures: ["after(x)[i].X == x[i].X + 2"] }
  - { id: SWAP-1, name: two items of a list of any length change places, function: calc.Swap, requires: ["0 <= i && i < len(x)", "0 <= j && j < len(x)"], ensures: ["after(x)[i] == x[j] && after(x)[j] == x[i]", "every(k, 0, len(x), k == i || k == j || after(x)[k] == x[k])"] }
  - { id: SWAP-2, name: a swap keeps the items, function: calc.Swap, requires: ["len(x) <= 3", "0 <= i && i < len(x)", "0 <= j && j < len(x)"], ensures: ["sameItems(after(x), x)"] }
  - { id: SWAP-3, name: a swap in two steps loses an item, function: calc.SwapSlowly, requires: ["len(x) == 2", "x[0] == 1", "x[1] == 2", "i == 0", "j == 1"], ensures: ["sameItems(after(x), x)"] }
  - { id: BOTH-1, name: two lists that are apart, function: calc.Both, requires: ["len(x) > 0 && len(y) > 0", "apart(x, y)"], ensures: ["after(x)[0] == 1 && after(y)[0] == 2"] }
  - { id: BOTH-2, name: a write to one list is seen in the other, function: calc.Both, requires: ["len(x) == 1", "len(y) == 1", "x[0] == 7", "y[0] == 7", "!apart(x, y)"], ensures: ["after(x)[0] == 1"] }
  - { id: GIVE-1, name: a whole struct is written, function: calc.Give, requires: ["len(x) > 0"], ensures: ["after(x)[0].X == p.X && after(x)[0].Y == p.Y", "every(k, 1, len(x), after(x)[k].X == x[k].X)"] }
  - { id: OLD-1, name: an item read before the write is a copy, function: calc.Old, requires: ["len(x) > 0"], ensures: ["result.X == x[0].X && result.Y == x[0].Y", "after(x)[0].X == 9"] }
  - { id: OLD-2, name: an item read after the write is new, function: calc.New, requires: ["len(x) == 1", "x[0].X == 1", "x[0].Y == 2"], ensures: ["result.X == x[0].X"] }
  - { id: STEP-1, name: an index is read before the assignment sets it, function: calc.Step, requires: ["0 <= i && i < len(x)"], ensures: ["result == i + 1 && after(x)[i] == 5"] }
Y
prove
