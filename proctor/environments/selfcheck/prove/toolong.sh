#!/bin/sh
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/prove/lib.sh
project toolong
code <<'G'
func Wide(text string) []int32 { return make([]int32, len(text)) }
G
rules <<'Y'
  - { id: WIDE-1, name: a list as long as any text, function: calc.Wide, ensures: ["len(result) == len(text)"] }
  - { id: WIDE-2, name: a list as long as a text of some length, function: calc.Wide, requires: ["len(text) <= 1000"], ensures: ["len(result) == len(text)"] }
Y
prove
