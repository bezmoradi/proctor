#!/bin/sh
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/prove/lib.sh
project invalid
code <<'G'
type account struct{}

func (account) Close(a int) int { return a }

var Held = func(a int) int { return a }

func Same(a int, ok bool) int { return a }

func Named(a int) (total int) { return a }
G
rules <<'Y'
  - { id: NONE-1, name: no number is both, function: calc.Same, requires: ["a > 1", "a < 1"], ensures: ["result == 5"] }
  - { id: NONE-2, name: no int is so large, function: calc.Same, requires: ["a > 9223372036854775807"], ensures: ["result == 5"] }
  - { id: TEXT-1, name: n, function: calc.Same, ensures: ["result ="] }
  - { id: TEXT-2, name: n, function: calc.Same, ensures: ["result == a / 2"] }
  - { id: TEXT-3, name: n, function: calc.Same, ensures: ["result == b"] }
  - { id: TEXT-4, name: n, function: calc.Same, ensures: ["result"] }
  - { id: TEXT-5, name: n, function: calc.Same, ensures: ["ok < true"] }
  - { id: TEXT-6, name: n, function: calc.Same, ensures: ["0 <= a <= 5"] }
  - { id: TEXT-7, name: n, function: calc.Same, ensures: ["ok == a"] }
  - { id: TEXT-8, name: n, function: calc.Same, ensures: ["result == 1.5"] }
  - { id: TEXT-9, name: n, function: calc.Same, ensures: ["result == int(a)"] }
  - { id: TEXT-10, name: n, function: calc.Same, requires: ["result == a"], ensures: ["true"] }
  - { id: TEXT-11, name: n, function: calc.Same, ensures: ["result == a // || true"] }
  - { id: TEXT-12, name: n, function: calc.Same, ensures: ["!a"] }
  - { id: TEXT-13, name: n, function: calc.Same, ensures: ["a && ok"] }
  - { id: TEXT-14, name: n, function: calc.Named, ensures: ["result == a"] }
  - { id: TEXT-15, name: n, function: calc.Same, ensures: ["ok + 1 == 2"] }
  - { id: GONE-1, name: n, function: calc.Missing, ensures: ["true"] }
  - { id: GONE-2, name: n, function: calculator.Same, ensures: ["true"] }
  - { id: GONE-3, name: n, function: calc.Close, ensures: ["true"] }
  - { id: GONE-4, name: n, function: calc.account.Close, ensures: ["true"] }
  - { id: GONE-5, name: n, function: calc.Held, ensures: ["true"] }
  - { id: GONE-6, name: n, function: proctor.Same, ensures: ["true"] }
Y
prove
