#!/bin/sh
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/languages/lib.sh
language within
cat >shop/price.py <<'P'
def fee(account, limit):
    if not account and limit == 5000:
        return 1
    return 0
P
translated fee <<J
{"assumes": "limit fits 16 bits",
 "params": [{"name": "account", "type": "bool", "nilable": true}, {"name": "limit", "type": "int16", "within": "account"}],
 "results": [{"name": "result", "type": "int8"}],
 "steps": [
  {"kind": "branch", $(at 2), "condition": {"op": "and", "args": [
    {"op": "not", "args": [{"op": "var", "name": "account"}]},
    {"op": "eq", "args": [{"op": "var", "name": "limit"}, {"op": "const", "type": "int16", "number": "5000"}]}]},
   "then": [{"kind": "return", $(at 3), "values": [{"op": "const", "type": "int8", "number": "1"}]}]},
  {"kind": "return", $(at 4), "values": [{"op": "const", "type": "int8", "number": "0"}]}]}
J
cat >proctor/proofs/rules.yaml <<'R'
proofs:
  - { id: FEE-1, name: no fee, function: "python:shop/price.py:fee", ensures: ["result == 0"] }
  - { id: FEE-2, name: a limit reads as 0 without an account, function: "python:shop/price.py:fee", ensures: ["account != nil || limit == 0"] }
  - { id: FEE-3, name: no fee with an account, function: "python:shop/price.py:fee", requires: ["account != nil"], ensures: ["result == 0"] }
R
prove
