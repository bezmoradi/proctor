#!/bin/sh
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/prove/planting.sh
project differs-held
code <<'G'
type Rule struct{ Words []string }

func Drop(r []Rule) { r[0].Words = nil }

func Wipe(r []Rule) { r[0].Words[0] = "" }

func Pair() []Rule { return []Rule{{Words: []string{"a"}}, {}} }
G
planting
differs an-empty-list-for-nil 's/r\[0\].Words = nil/r[0].Words = []string{}/' <<'Y'
  - { id: DROP, name: n, function: calc.Drop, requires: ["len(r) == 1"], ensures: ["true"] }
Y
differs a-text-in-a-list-in-an-item 's/Words\[0\] = ""/Words[0] = "x"/' <<'Y'
  - { id: WIPE, name: n, function: calc.Wipe, requires: ["len(r) == 1", "len(r[0].Words) == 1"], ensures: ["true"] }
Y
differs a-list-in-an-item-of-a-result 's/{}}/{Words: []string{"b"}}}/' <<'Y'
  - { id: PAIR, name: n, function: calc.Pair, ensures: ["true"] }
Y
