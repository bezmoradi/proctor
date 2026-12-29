#!/bin/sh
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/languages/lib.sh
language refuses
discount
rules <<'Y'
  - { id: KEPT-1, name: the rules refuse a wrong discount, function: "python:shop/price.py:discount", requires: ["off >= 0", "price >= 0"], ensures: ["result <= price", "result >= 0"], refuses: ["price == 9 && off == 2 && result == 11"] }
  - { id: LOOSE-1, name: the rules let a wrong discount pass, function: "python:shop/price.py:discount", requires: ["off >= 0", "price >= 0"], ensures: ["result <= price", "result >= 0"], refuses: ["price == 9 && off == 2 && result == 9"] }
Y
prove
