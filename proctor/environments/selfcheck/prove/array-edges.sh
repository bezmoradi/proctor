#!/bin/sh
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/prove/lib.sh
project edges
code <<'G'
type Node struct {
	Value    int
	Children [2][]Node
}

type Pair struct{ L []Tree }

type Tree struct {
	N    int
	Kids [2]Pair
}

type Ptrs struct {
	N int
	A [2][]*int
}

type Errs struct {
	N int
	A [2]error
}

func Value(n Node) int { return n.Value }

func Count(t Tree) int { return t.N }

func First(x []Ptrs) int {
	if len(x) == 0 {
		return 0
	}
	return x[0].N
}

func FirstErr(x []Errs) int {
	if len(x) == 0 {
		return 0
	}
	return x[0].N
}

func Nodes(x []Node) int { return len(x) }

type Tier struct{ Rates [2]int }

type Box struct {
	n  int
	in [2]Tier
}

func Empty(a [0]int) (n int) {
	for _, v := range a {
		n += v
	}
	return
}

func Key(t []Tier) (n int) {
	for i := range t[5].Rates {
		n += i
	}
	return
}

func Nil(b *Box) (n int) {
	for range b.in {
		n++
	}
	return
}

func Lit(x []int) (n int) {
	for k := range [2]int{x[0], 1} {
		n += k
	}
	return
}

func Blank(t []Tier) (n int) {
	for i, _ := range t[0].Rates {
		n += i
	}
	return
}

func at(x []Tier) int { return len(x) - 1 }

func Called(t []Tier) (n int) {
	for i := range t[at(t)].Rates {
		n += i
	}
	return
}

func Ends(a [3]int) bool { return true }

func Apart(x []int, t []Tier) {}

func Hides(b Box) int { return b.n }

type Gate struct{ N int }

type House struct {
	Doors [2]Gate
	Own   []Gate
	Grid  [2][2]int
	Nums  []int
}

func One(h *House) { h.Doors[0].N = 3 }

func Cell(h *House) { h.Grid[1][0] = 3 }

func Whole(h *House) { h.Doors = [2]Gate{} }
G
rules <<'Y'
  - { id: NODE-1, name: a struct that holds lists of itself in an array, function: calc.Value, ensures: [result == n.Value] }
  - { id: TREE-1, name: the same through another struct, function: calc.Count, ensures: [result == t.N] }
  - { id: PTRS-1, name: arrays of lists of pointers in an item, function: calc.First, ensures: ["len(x) == 0 || result == x[0].N"] }
  - { id: ERRS-1, name: an array of errors in an item, function: calc.FirstErr, ensures: ["len(x) == 0 || result == x[0].N"] }
  - { id: NODES-1, name: a list of such structs, function: calc.Nodes, ensures: [result == len(x)] }
  - { id: EMPTY-1, name: range over an empty array, function: calc.Empty, ensures: [n == 0] }
  - { id: KEY-1, name: range reads no array for its index alone, function: calc.Key, ensures: [n == 1] }
  - { id: NIL-1, name: nor one behind a nil pointer, function: calc.Nil, ensures: [n == 2] }
  - { id: LIT-1, name: nor one written out, function: calc.Lit, ensures: [n == 1] }
  - { id: BLANK-1, name: range that also names the value reads it, function: calc.Blank, ensures: [n == 1] }
  - { id: CALLED-1, name: range reads an array a call gives, function: calc.Called, ensures: [n == 1] }
  - { id: ENDS-1, name: the ends of every still see the array, function: calc.Ends, requires: ["a[0] >= 0 && a[0] <= 3"], ensures: ["every(a, 0, a[0], a >= 0)"] }
  - { id: APART-1, name: lists of other items, function: calc.Apart, requires: ["apart(x, t)"], ensures: [len(x) >= 0] }
  - { id: HIDES-1, name: an array of a name that every hides, function: calc.Hides, ensures: ["every(b, 0, 2, b.in[0].Rates[0] == 1)"] }
  - { id: HIDES-2, name: a field of a name that every hides, function: calc.Hides, ensures: ["every(b, 0, 2, b.n == 1)"] }
  - { id: HIDES-3, name: a field beside the number, function: calc.Hides, ensures: ["every(i, 0, 2, b.n == result)"] }
  - { id: ONE-1, name: a field of an item, function: calc.One, ensures: ["after(h.Doors[0].N) == 3"] }
  - { id: CELL-1, name: an item of an inner array, function: calc.Cell, ensures: ["after(h.Grid[1][0]) == 3"] }
  - { id: WHOLE-1, name: the whole array, function: calc.Whole, ensures: ["after(h.Doors[0].N) == 0"] }
Y
prove
