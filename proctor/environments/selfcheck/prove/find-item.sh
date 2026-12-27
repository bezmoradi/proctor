#!/bin/sh
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/prove/lib.sh
project find-item
code <<'G'
import "slices"

type pair struct {
	Done bool
	N    int8
}

func Has(x []int, v int) bool { return slices.Contains(x, v) }

func Typed(x []int8, v int8) bool { return slices.Contains[[]int8](x, v) }

func Pairs(x []pair, v pair) bool { return slices.Contains(x, v) }

func None(v int) bool { return slices.Contains([]int(nil), v) || slices.Contains([]int{}, v) }
G
rules <<'Y'
  - { id: HAS-1, name: an item is found wherever it is, function: calc.Has, ensures: ["result == some(i, 0, len(x), x[i] == v)"] }
  - { id: HAS-2, name: the first item is not looked at, function: calc.Has, ensures: ["result == some(i, 1, len(x), x[i] == v)"] }
  - { id: HAS-3, name: the item type written out, function: calc.Typed, ensures: ["result == some(i, 0, len(x), x[i] == v)"] }
  - { id: HAS-4, name: a list of structs, function: calc.Pairs, ensures: ["result == some(i, 0, len(x), x[i].Done == v.Done && x[i].N == v.N)"] }
  - { id: HAS-5, name: nothing is in an empty list, function: calc.None, ensures: ["!result"] }
Y
prove
