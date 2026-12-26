#!/bin/sh
fixture=$(pwd -P)/proctor/environments/selfcheck/languages/reader.py
. proctor/environments/selfcheck/prove/lib.sh

language() {
	project "$1"
	cat >proctor/proctor.yaml <<'Y'
project: languages
manifest: manifest.yaml
environment: { up: env/up.sh, down: env/down.sh }
time_limits: { max_call: 3s }
drivers:
  cli: { official: cli, policy: { commands: { ok: { program: echo, args: [hello], kind: observe } } } }
  python:
    command: [python3, reader.py]
    operations: { translate: observe, run: observe }
Y
	mkdir -p proctor/drivers/python shop answers
	cp "$fixture" proctor/drivers/python/reader.py
	cat >shop/price.py <<'P'
def discount(price, off):
    if off > price:
        return 0
    return price - off


def more(price):
    return price + 1


def share(price, people):
    return price // people
P
}

translated() {
	{
		printf '{"function": '
		cat
		printf '}\n'
	} >"answers/$1.json"
}

at() { printf '"file": "shop/price.py", "line": %s' "$1"; }

discount() {
	translated discount <<J
{"assumes": "the arguments lie between -128 and 127",
 "params": [{"name": "price", "type": "int8"}, {"name": "off", "type": "int8"}],
 "results": [{"name": "result", "type": "int9"}],
 "steps": [
  {"kind": "branch", $(at 2), "condition": {"op": "lt", "args": [{"op": "var", "name": "price"}, {"op": "var", "name": "off"}]},
   "then": [{"kind": "return", $(at 3), "values": [{"op": "const", "type": "int9", "number": "0"}]}]},
  {"kind": "return", $(at 4), "values": [{"op": "sub", "args": [
   {"op": "convert", "type": "int9", "args": [{"op": "var", "name": "price"}]},
   {"op": "convert", "type": "int9", "args": [{"op": "var", "name": "off"}]}]}]}]}
J
}

more() {
	translated "$1" <<J
{"assumes": "price lies between -128 and 127",
 "params": [{"name": "price", "type": "int8"}], "results": [{"name": "result", "type": "int9"}],
 "steps": [{"kind": "return", $(at 8), "values": [{"op": "add", "args": [
  {"op": "convert", "type": "int9", "args": [{"op": "var", "name": "price"}]}, {"op": "const", "type": "int9", "number": "$2"}]}]}]}
J
}

one_rule() {
	{
		echo 'proofs:'
		for f in "$@"; do
			one_proof "$f"
		done
	} >proctor/proofs/rules.yaml
}

one_proof() {
	printf '  - { id: "%s", name: n, function: "python:shop/price.py:%s", ensures: ["result == result"] }\n' "$1" "$1"
}
