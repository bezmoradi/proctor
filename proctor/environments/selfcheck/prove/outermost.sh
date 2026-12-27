#!/bin/sh
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/prove/lib.sh
project outermost
code <<'G'
func Left(limit, cost int64) int64 { return max(limit-cost, 1) }

func Least(a, b, c int8) int8 { return min(a, b, c) }

func Most(a, b uint8) uint8 { return max(a, 7, b) }

func Texts(a, b string) string { return max(a, b) }
G
rules <<'Y'
  - { id: LEFT-1, name: something is always left, function: calc.Left, requires: ["limit > 0", "cost >= 0"], ensures: ["result >= 1", "result == 1 || result == limit - cost"] }
  - { id: LEFT-2, name: nothing can be left, function: calc.Left, requires: ["limit > 0", "cost >= 0"], ensures: ["result == limit - cost"] }
  - { id: LEAST-1, name: the least of three, function: calc.Least, ensures: ["result <= a && result <= b && result <= c", "result == a || result == b || result == c"] }
  - { id: MOST-1, name: unsigned numbers compare as such, function: calc.Most, ensures: ["result >= 7 && result >= a && result >= b", "result == a || result == b || result == 7"] }
  - { id: MOST-2, name: never over 200, function: calc.Most, ensures: ["result <= 200"] }
  - { id: TEXT-1, name: texts, function: calc.Texts, ensures: ["true"] }
Y
prove
