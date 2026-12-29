#!/bin/sh
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/languages/lib.sh
language another
discount
rules <<'Y'
  - id: OFF-1
    name: a discount never passes the price
    function: "python:shop/price.py:discount"
    requires: ["off >= 0", "price >= 0"]
    ensures: ["result <= price", "result >= 0"]
Y
prove --another-result OFF-1
