#!/bin/sh
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/prove/lib.sh
project counted
code <<'G'
func Plain(n int) int { return n }
G
rules <<'Y'
  - { id: EQUAL-1, name: a rule that reads no item, function: calc.Plain, ensures: ["every(i, 0, 2, n == result)"] }
  - { id: EQUAL-2, name: one that some break, function: calc.Plain, ensures: ["some(i, 0, 2, n != result)"] }
  - { id: COUNT-1, name: counts to a parameter, function: calc.Plain, requires: [n <= 5], ensures: ["every(i, 0, n, i < result)"] }
  - { id: COUNT-2, name: a wrong one, function: calc.Plain, requires: [n <= 5], ensures: ["every(i, 0, n, i < result - 1)"] }
  - { id: COUNT-3, name: counts from below zero, function: calc.Plain, requires: [n >= 0], ensures: ["every(i, -3, 0, i < result)"] }
  - { id: COUNT-4, name: counts to a hundred, function: calc.Plain, requires: [n >= 0], ensures: ["every(i, 0, 100, n + i >= result)"] }
  - { id: GIVEN-1, name: in requires, function: calc.Plain, requires: ["every(i, 0, 2, n > i)"], ensures: [result > 1] }
  - { id: SOME-1, name: one of them, function: calc.Plain, requires: [n == 1], ensures: ["some(i, 0, 2, i == result)"] }
Y
prove
