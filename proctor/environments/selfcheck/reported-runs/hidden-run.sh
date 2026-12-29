#!/bin/sh
tmp=$(mktemp -d) || exit 9
checks=$PWD/proctor/environments/selfcheck
. proctor/environments/selfcheck/reported-runs/hidden.sh
roots=", files: { roots: { text: '$tmp/text' } }"
project hidden
mkdir -p proctor/drivers/database
python3 -I "$checks/reported-runs/hidden-driver.py" "$checks/review/reader.py" "$tmp/text" proctor/drivers/database/driver.py || exit 9
sed 's/^drivers:/&\
  database: { command: [python3, driver.py], operations: { read: observe }, policy: {} }\
  files: { official: fs, policy: { roots: [text] } }/' proctor/proctor.yaml >"$tmp/with" && cp "$tmp/with" proctor/proctor.yaml
says='equal: { $.exit_code: 0 }' logged='equal: { $.exit_code: 0 }, contains: { $.stdout_text: logged }'
{
	echo 'scenarios:'
	for form in $(forms); do
		echo "  - { id: SAYS-$form, name: n, $(step says "$form" 'equal: { $.exit_code: 0, $.stdout_text: other, $.stderr_text: other }') }"
		echo "  - { id: MATCHES-$form, name: n, $(step says "$form" "$says, matches: { \$.stdout_text: \"^nothing$\" }") }"
		echo "  - { id: KEEPS-$form, name: n, transcript: true, $(step says "$form" "$says, contains: { \$.stdout_text: \"the key\" }") }"
		echo "  - { id: LOGS-$form, name: n, $(step logs "$form" "$logged") }"
		echo "  - { id: ERRS-$form, name: n, $(step errs "$form" "$logged") }"
		echo "  - { id: ITEM-$form, name: n, approved_log: true, $(step item "$form" "$logged") }"
		lines="do: files.read, with: { root: text, path: \"$form\", format: lines }"
		echo "  - { id: LISTS-$form, name: n, steps: [{ id: s, $lines, expect: { any: { \$.lines: other } } }] }"
		echo "  - { id: LINES-$form, name: n, transcript: true, steps: [{ id: s, $lines, expect: { present: [\$.lines] } }] }"
		for how in cuts fails words dies; do
			echo "  - { id: $(echo $how | tr a-z A-Z)-$form, name: n, steps: [{ id: s, do: database.read, with: { what: $how $form }, expect: { equal: { \$.said: other } } }] }"
		done
	done
} >proctor/specs/a.yaml
commit base
python3 -I "$checks/reported-runs/hidden.py" "$tmp" run
