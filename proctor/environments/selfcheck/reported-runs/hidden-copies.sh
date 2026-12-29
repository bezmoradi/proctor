#!/bin/sh
tmp=$(mktemp -d) || exit 9
checks=$PWD/proctor/environments/selfcheck
. proctor/environments/selfcheck/reported-runs/hidden.sh
project hidden
printf 'mutation: { mutants: mutants.yaml }\ndiscovery: discovery.yaml\n' >>proctor/proctor.yaml
for form in $(forms); do
	echo "- { id: UP-$form, title: n, edits: [{ file: which, find: \"00\", replace: \"$form\" }], killed_by: [A-1] }"
	echo "- { id: SAYS-$form, title: n, edits: [{ file: app.sh, find: \"cat \\\"\$text\\\";\", replace: \"cat $tmp/text/$form;\" }], killed_by: [A-1] }"
done >proctor/mutants.yaml
says='equal: { $.exit_code: 0 }, matches: { $.stdout_text: "(?s)fine.*" }'
{
	printf 'version: 1\nseeds: [1]\nbudget: { cases: 26, wall: 1m, shrink: 0 }\ncases:\n'
	for form in $(forms); do
		echo "  - { table: T-$form, domains: { form: { enum: { values: [\"$form\"] } } } }"
	done
} >proctor/discovery.yaml
{
	echo "scenarios: [{ id: A-1, name: n, $(step says 00 "$says") }]"
	echo 'tables:'
	for form in $(forms); do
		echo "  - { id: T-$form, name: n, columns: [case, form], rows: [[R-$form, \"00\"]], $(step says '${row.form}' "$says") }"
	done
} >proctor/specs/a.yaml
commit base
python3 -I "$checks/reported-runs/hidden.py" "$tmp" copies
