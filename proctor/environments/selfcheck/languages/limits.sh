#!/bin/sh
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/languages/lib.sh
language limits
python3 - <<'P'
def write(name, text):
    with open("answers/" + name + ".json", "w", encoding="utf-8") as f:
        f.write('{"function": {"assumes": "nothing", ' + text + "}}\n")


def given(value):
    at = '"file": "shop/price.py", "line": 1'
    return '"params": [{"name": "a", "type": "int8"}], "results": [{"name": "result", "type": "int8"}], "steps": [{"kind": "return", ' + at + ', "values": [' + value + "]}]"


a = '{"op": "var", "name": "a"}'
write("many", '"params": [' + ", ".join(["{}"] * 300_000) + "]")
write("deep", given('{"op": "neg", "args": [' * 1001 + a + "]}" * 1001))
write("nested", '"steps": ' + "[" * 9000 + "]" * 9000)
write("long", '"params": [{"name": "' + "a" * 5000 + '", "type": "int8"}]')
write("huge", '"free": "' + "a" * (17 << 20) + '"')
P
one_rule many deep nested long huge
prove
