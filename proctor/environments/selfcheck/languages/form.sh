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
says within '{"function": {"assumes": "x", "params": [{"name": "a", "type": "int8", "within": "p"}]}}'
says withinitself '{"function": {"assumes": "x", "params": [{"name": "p", "type": "bool", "nilable": true, "within": "p"}]}}'
says withinplain '{"function": {"assumes": "x", "params": [{"name": "p", "type": "bool"}, {"name": "a", "type": "int8", "within": "p"}]}}'
says withinresult '{"function": {"assumes": "x", "params": [{"name": "a", "type": "int8", "within": "r"}], "results": [{"name": "r", "type": "bool", "nilable": true}]}}'
says withinlist '{"function": {"assumes": "x", "params": [{"name": "s", "type": "int64"}, {"name": "n", "type": "int64"}], "memories": [{"name": "m", "type": "uint8[]"}], "free": "f", "given": [{"name": "t", "start": "s", "length": "n", "most": 9, "within": "p", "items": [{"memory": "m"}]}]}}'
says withincircle '{"function": {"assumes": "x", "params": [{"name": "p", "type": "bool", "nilable": true, "within": "q"}, {"name": "q", "type": "bool", "nilable": true, "within": "p"}]}}'
says withinloop '{"function": {"assumes": "x", "params": [{"name": "p", "type": "bool", "nilable": true}, {"name": "a", "type": "int8", "within": "p"}], "steps": [{"kind": "loop", "file": "shop/price.py", "line": 1, "condition": {"op": "var", "name": "p"}, "loop": {"line": "for", "variables": [{"name": "a", "type": "int8", "within": "p"}]}}]}}'
says nilnumber '{"function": {"assumes": "x", "params": [{"name": "a", "type": "int8", "nilable": true}]}}'
says again '{"function": {"assumes": "x", "params": [{"name": "a", "type": "int8"}, {"name": "a", "type": "int8"}]}}'
lists() { printf '{"function": {"assumes": "x", "params": [{"name": "s", "type": "int64"}, {"name": "n", "type": "int64", "aliases": ["size"]}], "memories": [{"name": "m", "type": "uint8[]"}], "free": "f", "given": [%s]}}' "$1"; }
list() { printf '{"name": "%s", "start": "s", "length": "n", "most": 9, "items": [%s]}' "$1" "$2"; }
plain='{"memory": "m"}'
says listagain "$(lists "$(list t "$plain"), $(list t "$plain")")"
says listasalias "$(lists "$(list size "$plain")")"
says fieldagain "$(lists "$(list t '{"name": ".a", "memory": "m"}, {"name": ".a", "memory": "m"}')")"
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
says looplist '{"function": {"assumes": "x", "params": [{"name": "s", "type": "int64"}, {"name": "n", "type": "int64"}], "memories": [{"name": "m", "type": "uint8[]"}], "free": "f", "steps": [{"kind": "loop", "file": "shop/price.py", "line": 1, "condition": {"op": "lt", "args": [{"op": "var", "name": "n"}, {"op": "var", "name": "s"}]}, "loop": {"line": "for", "variables": [{"name": "s", "type": "int64"}], "lists": [{"name": "t", "start": "s", "length": "n", "most": 9, "items": [{"memory": "m"}]}]}}]}}'
long='{"op": "const", "type": "int64", "number": "1"}'
start='{"name": "s", "type": "int64"}'
size='{"name": "b", "type": "int64"}'
stores() { printf '{"function": {%s, "memories": [{"name": "m", "type": "uint8[]"}], "free": "f", "steps": [{"kind": "%s", %s, "targets": [%s], "values": [%s]}]}}' "$head" "$1" "$(at 1)" "$2" "$3"; }
sets() { printf '{"function": {"assumes": "x", "params": [{"name": "s", "type": "int64"}, {"name": "s2", "type": "bool"}], "memories": [{"name": "m", "type": "uint8[]"}], "free": "f", "given": [%s]}}' "$1"; }
named() { printf '{"name": "%s", "start": "s", "length": "s", "capacity": "s", "set": "%s", "most": 9, "items": [%s]}' "$1" "$2" "$plain"; }
does kind "{\"kind\": \"goto\", $(at 1)}"
does watch "{\"kind\": \"watch\", $(at 1), \"values\": [$a], \"what\": \"a\"}"
does watchbranch "{\"kind\": \"watch branch\", $(at 1), \"condition\": $a, \"then\": []}"
does extra "{\"kind\": \"panic\", $(at 1), \"what\": \"x\", \"then\": []}"
does condition "{\"kind\": \"branch\", $(at 1), \"condition\": $a}"
does nocondition "{\"kind\": \"branch\", $(at 1)}"
does retyped "{\"kind\": \"assign\", $(at 1), \"targets\": [{\"name\": \"a\", \"type\": \"int16\"}], \"values\": [$a]}"
does wrongvalue "{\"kind\": \"assign\", $(at 1), \"targets\": [{\"name\": \"b\", \"type\": \"int16\"}], \"values\": [$a]}"
does roomless "{\"kind\": \"room\", $(at 1), \"targets\": [$start, $size], \"values\": [$long, $long]}"
says roomtyped "$(stores room "$start, $size" "$a, $long")"
says roomalone "$(stores room "$start, $size" "$long")"
says roomplace "$(stores room "$size" "$long, $long")"
says roomtwice "$(stores room "$size, $size" "$long, $long")"
says roomfree "$(stores room "$start, {\"name\": \"f\", \"type\": \"int64\"}" "$long, $long")"
says freeassigned "$(stores assign '{"name": "f", "type": "int64"}' "$long")"
says freeany "$(stores any '{"name": "f", "type": "int64"}' "$long, $long")"
says setagain "$(sets "$(named t s2), $(named s2 s2), $(named s2 s2)")"
does outside '{"kind": "panic", "file": "../price.py", "line": 1, "what": "x"}'
does noline '{"kind": "panic", "file": "shop/price.py", "what": "x"}'
does nowhat "{\"kind\": \"panic\", $(at 1)}"
prove | grep -vE '^UNKNOWN'
