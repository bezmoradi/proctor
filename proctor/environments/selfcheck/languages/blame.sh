#!/bin/sh
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/languages/lib.sh
language blame
number() { printf '{"op": "const", "type": "int32", "number": "%s"}' "$1"; }
name() { printf '{"op": "var", "name": "%s"}' "$1"; }
returned() { printf '{"kind": "return", %s, "values": [%s]}' "$(at "$1")" "$2"; }
set_left() { printf '{"kind": "assign", %s, "targets": [{"name": "left", "type": "int32"}], "values": [%s]}' "$(at "$1")" "$2"; }
function() {
	printf '{"assumes": "a number fits 32 bits", "params": [{"name": "price", "type": "int32"}], "results": [{"name": "result", "type": "int32"}], "steps": [%s]}' "$2" | translated "$1"
}
positive='{"op": "lt", "args": ['$(number 0)', '$(name price)']}'
function falls "$(printf '{"kind": "branch", %s, "condition": %s, "then": [%s]}' "$(at 2)" "$positive" "$(returned 3 "$(name price)")")"
function calls "$(printf '{"kind": "call", %s, "targets": [{"name": "x", "type": "int32"}], "body": [%s]}, %s' "$(at 4)" "$(set_left 7 "$(number 1)")" "$(returned 5 "$(name x)")")"
function early "$(printf '{"kind": "branch", %s, "condition": %s, "then": [%s]}, %s' "$(at 2)" "$positive" "$(set_left 3 "$(number 1)")" "$(returned 4 "$(name left)")")"
function range "$(printf '{"kind": "any", %s, "targets": [{"name": "n", "type": "int64"}], "values": [{"op": "const", "type": "int64", "number": "5"}, {"op": "const", "type": "int64", "number": "3"}]}, %s' "$(at 2)" "$(returned 4 "$(number 1)")")"
counted() {
	step='{"op": "sub", "args": ['$(name left)', '$(number 1)']}'
	inside='{"op": "lt", "args": ['$(number 0)', '$(name left)']}'
	function "$1" "$(set_left 2 "$(name price)"), $(printf '{"kind": "loop", %s, "condition": %s, "body": [%s], "loop": {"line": "while left > 0:", "left": %s, "variables": [{"name": "left", "type": "int32"}]}}' "$(at 3)" "$inside" "$(set_left 4 "$step")" "$2"), $(returned 5 "$(number 0)")"
}
counted rises "$(name price)"
counted negative '{"op": "sub", "args": ['"$(name left)"', '"$(number 5)"']}'
translated outside <<J
{"assumes": "a number fits 32 bits", "params": [{"name": "price", "type": "int32"}], "results": [{"name": "result", "type": "int32"}],
 "memories": [{"name": "m", "type": "int32[]"}], "free": "free",
 "steps": [{"kind": "return", $(at 2), "values": [{"op": "item", "args": [$(name m), {"op": "const", "type": "int64", "number": "99"}]}]}]}
J
one_rule outside falls calls early range rises negative
prove
