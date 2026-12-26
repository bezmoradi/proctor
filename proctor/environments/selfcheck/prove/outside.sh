#!/bin/sh
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/prove/lib.sh
project outside
code <<'G'
func Length(x []int) int { return len(x) }

func Size(s string) int { return len(s) }

func Count(x []int, a uint32) int { return len(x) }
G
rules <<'Y'
  - { id: ITEM-1, name: an index nothing guards, function: calc.Length, requires: ["x[0] > 0"], ensures: ["true"] }
  - { id: ITEM-2, name: an index an earlier rule guards, function: calc.Length, requires: ["len(x) > 0", "x[0] > 0"], ensures: ["x[0] > 0 && result > 0"] }
  - { id: ITEM-3, name: an index a rule before the other side of && guards, function: calc.Length, ensures: ["len(x) < 2 || x[1] == x[1]"] }
  - { id: ITEM-4, name: an index behind the end, function: calc.Length, requires: ["len(x) == 1", "x[0] == 3"], ensures: ["x[1] == 0 || result == 1"] }
  - { id: EVERY-1, name: an end of every past the list, function: calc.Length, requires: ["len(x) == 1", "x[0] == 3"], ensures: ["every(i, 0, 2, x[i] == 3)"] }
  - { id: SLICE-1, name: a slice past the end, function: calc.Length, requires: ["len(x) == 2", "x[0] == 3", "x[1] == 4"], ensures: ["sorted(x[1:3])"] }
  - { id: TEXT-1, name: a byte of an empty text, function: calc.Size, requires: ["len(s) == 0"], ensures: ["s[0] == 'a'"] }
  - { id: NONE-1, name: no list is that short, function: calc.Length, requires: ["len(x) < 0"], ensures: ["true"] }
  - { id: NONE-2, name: no list is both, function: calc.Length, requires: ["len(x) == 2", "sorted(x)", "x[0] > x[1]"], ensures: ["true"] }
  - { id: LONG-1, name: a list too long to try, function: calc.Length, requires: ["len(x) > 5000000"], ensures: ["result > 0"] }
  - { id: RARE-1, name: an index behind the end for one number in many, function: calc.Count, requires: ["len(x) != 1 || x[0] == 7"], ensures: ["a * a * a != 1860867 || len(x) != 1 || x[1] <= 5 || x[1] > 5"] }
Y
prove
