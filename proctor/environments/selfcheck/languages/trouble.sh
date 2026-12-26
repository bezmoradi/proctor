#!/bin/sh
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/languages/lib.sh
language trouble
more more 1
one_rule stops more hangs more fails more
awk '/id: "more"/ { n++; sub("\"more\"", "more" n) } { print }' proctor/proofs/rules.yaml >"$tmp/rules" && cp "$tmp/rules" proctor/proofs/rules.yaml
prove
sed 's/"protocol": 2/"protocol": 1/' "$fixture" >proctor/drivers/python/reader.py
one_rule more
prove 2>&1 | sed -E 's/this proctor \([^)]*\)/this proctor (VERSION)/'
echo 'import nothing_there' >proctor/drivers/python/reader.py
prove
