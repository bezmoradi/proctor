#!/bin/sh
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/languages/lib.sh
language branches
cat >shop/price.py <<'P'
def up(n):
    i = 0
    while i < n:
        i += 1
    return i


def count(n, k):
    return up(n) if k < 7 else -1 if k * 3 + 5 == 370370372 else up(n)
P
variable() { printf '{"op": "var", "name": "%s"}' "$1"; }
number() { printf '{"op": "const", "type": "int64", "number": "%s"}' "$1"; }
counts() {
	translated count <<J
{"assumes": "nothing",
 "params": [{"name": "n", "type": "int64"}, {"name": "k", "type": "int64"}], "results": [{"name": "result", "type": "int64"}],
 "steps": [
  {"kind": "assign", $(at 2), "targets": [{"name": "i", "type": "int64"}], "values": [$(number 0)]},
  {"kind": "loop", $(at 3), "condition": {"op": "lt", "args": [$(variable i), $(variable n)]},
   "body": [{"kind": "assign", $(at 4), "targets": [{"name": "i", "type": "int64"}], "values": [{"op": "add", "args": [$(variable i), $(number 1)]}]}],
   "loop": {"line": "while i < n:", "called": "up"}},
  {"kind": "branch", $(at 5), "condition": {"op": "lt", "args": [$(variable k), $(number 7)]},
   "then": [{"kind": "return", $(at 5), "values": [$(variable i)]}],
   "else": [{"kind": "branch", $(at 5), "condition": {"op": "eq", "args": [{"op": "add", "args": [{"op": "mul", "args": [$(variable k), $(number 3)]}, $(number 5)]}, $(number 370370372)]},
    "then": [{"kind": "return", $(at 5), "values": [$1]}],
    "else": [{"kind": "return", $(at 5), "values": [$(variable i)]}]}]}]}
J
}
rules <<'Y'
  - id: COUNT
    name: n
    function: "python:shop/price.py:count"
    requires: ["n >= 0", "n <= 3"]
    ensures: ["result == n || k > 7"]
Y
echo "== right"
counts "$(number -1)"
prove
echo "== wrong-in-the-second-branch"
counts "$(variable i)"
prove
