#!/bin/sh
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/languages/lib.sh
language shown
odd='\u001b[31m\u202eback\n\u0007'
sed "s/ODD/$(printf '%s' "$odd" | sed 's/\\/\\\\/g')/g" >answers/what.json <<J
{"function": {"assumes": "nothing", "results": [{"name": "result", "type": "int8"}], "steps": [{"kind": "unsupported", $(at 1), "what": "a decorator ODD"}]}}
J
printf '{"missing": "no such function %s"}\n' "$odd" >answers/missing.json
printf '{"function": {"assumes": "nothing", "params": [{"name": "a%s", "type": "int8"}]}}\n' "$odd" >answers/name.json
more more 1
sed "s/price lies/price $(printf '%s' "$odd" | sed 's/\\/\\\\/g') lies/" answers/more.json >"$tmp/more" && cp "$tmp/more" answers/more.json
one_rule what missing name more fails
prove | cat -v
