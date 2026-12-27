#!/bin/sh
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/reported-runs/turns.sh

turns together
authoritative_binding
commit base
result='^(PASS|FAIL|ERROR) +[A-Z]+|^RESULT: [A-Z]+'
lines=3
for run in local rehearsal; do
	took 2
	mode=
	if [ "$run" = rehearsal ]; then
		mode='--authoritative --rehearse --base HEAD'
		: >"$tmp/downs-last"
	fi
	say "$run" "$result" proctor run $mode --instances 2 --report "$tmp/report.json"
	shown report.json said
done
