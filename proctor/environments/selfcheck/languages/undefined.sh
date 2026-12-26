#!/bin/sh
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/languages/lib.sh
language undefined
cat >shop/price.py <<'P'
def halved(code):
    step = -1 if code * 3 == 145833 else 1
    return 8 >> step


def shared(code):
    people = 0 if code * 3 == 145833 else 1
    return 8 // people


def guarded(code):
    step = -1 if code * 3 == 145833 else 1
    return 8 >> step if step >= 0 else 4

P
number() { printf '{"op": "const", "type": "int32", "number": "%s"}' "$1"; }
name() { printf '{"op": "var", "name": "%s"}' "$1"; }
rare='{"op": "eq", "args": [{"op": "mul", "args": [{"op": "convert", "type": "int64", "args": ['$(name code)']}, {"op": "const", "type": "int64", "number": "3"}]}, {"op": "const", "type": "int64", "number": "145833"}]}'
chosen() { printf '{"kind": "assign", %s, "targets": [{"name": "%s", "type": "int32"}], "values": [{"op": "choose", "args": [%s, %s, %s]}]}' "$(at "$1")" "$2" "$rare" "$(number "$3")" "$(number 1)"; }
followed='{"kind": "any", '$(at 2)', "targets": [{"name": "one", "type": "int64"}], "values": [{"op": "const", "type": "int64", "number": "1"}, {"op": "const", "type": "int64", "number": "1"}]}'
returned() { printf '{"kind": "return", %s, "values": [%s]}' "$(at "$1")" "$2"; }
shift='{"op": "shr", "args": ['$(number 8)', '$(name step)']}'
describe() { printf '{"assumes": "code fits 32 bits", "params": [{"name": "code", "type": "int32"}], "results": [{"name": "result", "type": "int32"}], "steps": [%s]}' "$1"; }
describe "$(chosen 2 step -1), $(returned 3 "$shift")" | translated halved
describe "$followed, $(chosen 2 step -1), $(returned 3 "$shift")" | translated followed
describe "$followed, $(chosen 7 people 0), $(returned 8 '{"op": "div", "args": ['"$(number 8)"', '"$(name people)"']}')" | translated shared
describe "$followed, $(chosen 12 step -1), $(returned 13 '{"op": "choose", "args": [{"op": "le", "args": ['"$(number 0)"', '"$(name step)"']}, '"$shift"', '"$(number 4)"']}')" | translated guarded
sed 's/^    file, name = args\["function"\].split(":")$/&\n    name = {"followed": "halved"}.get(name, name) if "cases" in args else name/' "$fixture" >proctor/drivers/python/reader.py
one_rule halved followed shared guarded
prove
