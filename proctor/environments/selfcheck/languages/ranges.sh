#!/bin/sh
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/languages/lib.sh
language ranges
picks() {
	translated more <<J
{"assumes": "price lies between -128 and 127",
 "params": [{"name": "price", "type": "int8"}, {"name": "start", "type": "int64"}, {"name": "length", "type": "int64"}], "results": [{"name": "result", "type": "int9"}],
 "memories": [{"name": "bytes", "type": "uint8[]"}], "free": "free",
 "given": [{"name": "note", "start": "start", "length": "length", "most": 1099511627776, "items": [{"memory": "bytes"}]}],
 "steps": [
  {"kind": "any", $(at 8), "targets": [{"name": "room", "type": "int64"}], "values": [{"op": "var", "name": "length"}, {"op": "const", "type": "int64", "number": "$1"}]},
  {"kind": "return", $(at 8), "values": [{"op": "add", "args": [{"op": "convert", "type": "int9", "args": [{"op": "var", "name": "price"}]}, {"op": "const", "type": "int9", "number": "1"}]}]}]}
J
}
rules <<'Y'
  - { id: ANY, name: n, function: "python:shop/price.py:more", ensures: ["result == price + 1"] }
  - { id: LONG, name: n, function: "python:shop/price.py:more", ensures: ["len(note) <= 1000"] }
  - { id: SHORT, name: n, function: "python:shop/price.py:more", requires: ["len(note) <= 1000"], ensures: ["result == price + 1"] }
Y
for greatest in 1099511627776 1000 -1; do
	echo "== up-to-$greatest"
	picks "$greatest"
	prove | grep -v '^  assumes'
done
echo "== none-that-fits"
printf '\n\ndef nine():\n    return 9\n' >>shop/price.py
translated nine <<J
{"assumes": "nothing", "results": [{"name": "result", "type": "int64"}], "steps": [
 {"kind": "any", $(at 16), "targets": [{"name": "one", "type": "int64"}], "values": [{"op": "const", "type": "int64", "number": "1"}, {"op": "const", "type": "int64", "number": "5"}]},
 {"kind": "return", $(at 16), "values": [{"op": "var", "name": "one"}]}]}
J
rules <<'Y'
  - { id: NINE, name: n, function: "python:shop/price.py:nine", ensures: ["result >= 1"] }
Y
prove | grep -v '^  assumes'
