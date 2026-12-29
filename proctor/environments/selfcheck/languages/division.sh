#!/bin/sh
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/languages/lib.sh
language division
printf '\n\ndef cut(price):\n    return int(price / 2)\n' >>shop/price.py
translated cut <<J
{"assumes": "price lies between -128 and 127",
 "params": [{"name": "price", "type": "int8"}], "results": [{"name": "result", "type": "int8"}],
 "steps": [{"kind": "return", $(at 16), "values": [{"op": "div", "args": [{"op": "var", "name": "price"}, {"op": "const", "type": "int8", "number": "2"}]}]}]}
J
rules <<'Y'
  - { id: CUT, name: a rule cuts toward zero in every language, function: "python:shop/price.py:cut", ensures: ["result == price / 2", "price - 2 * result == price % 2"] }
  - { id: CUT-DOWN, name: Python rounds down with //, function: "python:shop/price.py:cut", requires: ["price < 0"], ensures: ["price % 2 == 0 || result == price / 2 - 1"] }
Y
prove
rules <<'Y'
  - { id: CUT-WRAP, name: a language whose numbers Proctor does not know, function: "python:shop/price.py:cut", ensures: ["noOverflow()"] }
Y
prove
