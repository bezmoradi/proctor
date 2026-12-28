#!/bin/sh
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/languages/lib.sh
language mutants
discount
rules <<'Y'
  - id: OFF-1
    name: a discount never passes the price
    function: "python:shop/price.py:discount"
    requires: ["off >= 0", "price >= 0"]
    ensures: ["result <= price", "result >= 0"]
    mutants:
      - id: ADDS
        title: the discount is added
        edits:
          - { file: shop/price.py, find: price - off, replace: price + off }
          - { file: answers/discount.json, find: '"op": "sub"', replace: '"op": "add"' }
      - id: ZERO
        title: a discount over the price gives another price
        edits:
          - { file: shop/price.py, find: return 0, replace: return 9 }
          - { file: answers/discount.json, find: '"number": "0"', replace: '"number": "9"' }
      - id: APART
        title: only the running function changes
        edits: [{ file: shop/price.py, find: return 0, replace: return 1 }]
Y
prove --mutate
