#!/bin/sh
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/prove/lib.sh
project equal
code <<'G'
import "slices"

type pair struct {
	Done bool
	N    int8
}

func Same(x, y []int8) bool { return slices.Equal(x, y) }

func Empty(x []int8) bool { return slices.Equal(x, nil) }

func Pairs(x, y []pair) bool { return slices.Equal(x, y) }
G
rules <<'Y'
  - { id: SAME-1, name: the same length and items, function: calc.Same, ensures: ["result == (len(x) == len(y) && every(i, 0, len(x), x[i] == y[i]))"] }
  - { id: SAME-2, name: two empty lists are not the same, function: calc.Same, ensures: ["!result || len(x) > 0"] }
  - { id: EMPTY-1, name: an empty list equals nil, function: calc.Empty, ensures: ["result == (len(x) == 0)"] }
  - { id: PAIR-1, name: lists of structs, function: calc.Pairs, ensures: ["!result || len(x) == len(y) && every(i, 0, len(x), x[i].Done == y[i].Done && x[i].N == y[i].N)"] }
Y
prove
