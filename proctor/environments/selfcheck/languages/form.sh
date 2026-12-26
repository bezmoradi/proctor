#!/bin/sh
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/languages/lib.sh
language form
head='"assumes": "nothing", "params": [{"name": "a", "type": "int8"}], "results": [{"name": "result", "type": "int8"}]'
a='{"op": "var", "name": "a"}'
echo "proofs:" >proctor/proofs/rules.yaml
says() {
	one_proof "$1" >>proctor/proofs/rules.yaml
	printf '%s\n' "$2" >"answers/$1.json"
}
gives() { says "$1" "{\"function\": {$head, \"steps\": [{\"kind\": \"return\", $(at 1), \"values\": [$2]}]}}"; }
does() { says "$1" "{\"function\": {$head, \"steps\": [$2, {\"kind\": \"return\", $(at 9), \"values\": [$a]}]}}"; }
says neither '{}'
says both "{\"missing\": \"no\", \"function\": {$head}}"
says member "{\"function\": {$head, \"stepz\": []}}"
says case "{\"function\": {$head, \"Steps\": []}}"
says twice "{\"function\": {$head, \"steps\": [], \"steps\": []}}"
says null "{\"function\": {$head, \"steps\": null}}"
says silent '{"function": {"params": [], "steps": []}}'
says width '{"function": {"assumes": "x", "params": [{"name": "a", "type": "int129"}]}}'
says name '{"function": {"assumes": "x", "params": [{"name": "", "type": "int8"}]}}'
says memory '{"function": {"assumes": "x", "memories": [{"name": "m", "type": "int8[]"}]}}'
says nomemory '{"function": {"assumes": "x", "free": "f"}}'
says again '{"function": {"assumes": "x", "params": [{"name": "a", "type": "int8"}, {"name": "a", "type": "int8"}]}}'
gives operator "{\"op\": \"pow\", \"args\": [$a, $a]}"
gives counts "{\"op\": \"count\", \"args\": [$a, $a, $a, $a]}"
gives alone "{\"op\": \"add\", \"args\": [$a]}"
gives mixed "{\"op\": \"add\", \"args\": [$a, {\"op\": \"const\", \"type\": \"int64\", \"number\": \"1\"}]}"
gives typed "{\"op\": \"add\", \"type\": \"int8\", \"args\": [$a, $a]}"
gives large '{"op": "const", "type": "int8", "number": "128"}'
gives fraction '{"op": "const", "type": "int8", "number": "1.5"}'
gives json '{"op": "const", "type": "int8", "number": 1}'
gives unknown '{"op": "var", "name": "b"}'
gives truth "{\"op\": \"lt\", \"args\": [$a, $a]}"
gives more "$a, $a"
does kind "{\"kind\": \"goto\", $(at 1)}"
does extra "{\"kind\": \"panic\", $(at 1), \"what\": \"x\", \"then\": []}"
does condition "{\"kind\": \"branch\", $(at 1), \"condition\": $a}"
does nocondition "{\"kind\": \"branch\", $(at 1)}"
does retyped "{\"kind\": \"assign\", $(at 1), \"targets\": [{\"name\": \"a\", \"type\": \"int16\"}], \"values\": [$a]}"
does wrongvalue "{\"kind\": \"assign\", $(at 1), \"targets\": [{\"name\": \"b\", \"type\": \"int16\"}], \"values\": [$a]}"
does outside '{"kind": "panic", "file": "../price.py", "line": 1, "what": "x"}'
does noline '{"kind": "panic", "file": "shop/price.py", "what": "x"}'
does nowhat "{\"kind\": \"panic\", $(at 1)}"
prove | grep -vE '^UNKNOWN'
