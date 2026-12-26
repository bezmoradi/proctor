#!/bin/sh
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/languages/lib.sh
language verdicts
discount
more more 1
translated share <<J
{"assumes": "price is from 0 to 100, and people from 0 to 3",
 "params": [{"name": "price", "type": "uint8"}, {"name": "people", "type": "uint8"}], "results": [{"name": "result", "type": "uint8"}],
 "steps": [{"kind": "branch", $(at 12), "condition": {"op": "eq", "args": [{"op": "var", "name": "people"}, {"op": "const", "type": "uint8", "number": "0"}]},
   "then": [{"kind": "panic", $(at 12), "what": "division by zero"}]},
  {"kind": "return", $(at 12), "values": [{"op": "div", "args": [{"op": "var", "name": "price"}, {"op": "var", "name": "people"}]}]}]}
J
code <<'G'
func Same(a int8) int8 { return a }
G
rules <<'Y'
  - { id: OFF-1, name: a discount never passes the price, function: "python:shop/price.py:discount", requires: ["off >= 0", "price >= 0"], ensures: ["result <= price", "result >= 0"] }
  - { id: OFF-2, name: a discount leaves something, function: "python:shop/price.py:discount", requires: ["off == 5", "price == 5"], ensures: ["result > 0"] }
  - { id: MORE-1, name: one more is more, function: "python:shop/price.py:more", ensures: ["result == price + 1"] }
  - { id: SHARE-1, name: a share divides by the people, function: "python:shop/price.py:share", requires: ["price == 9"], ensures: ["result <= price"] }
  - { id: NONE-1, name: nothing is there, function: "python:shop/price.py:none", ensures: ["result == 0"] }
Y
prove
rules <<'Y'
  - { id: MORE-1, name: one more is more, function: "python:shop/price.py:more", ensures: ["result == price + 1"] }
  - { id: SAME-1, name: a Go function beside it, function: calc.Same, ensures: ["result == a"] }
Y
prove
proctor prove --json 2>/dev/null | grep -E '"(id|assumes)"' | tr -s ' '
