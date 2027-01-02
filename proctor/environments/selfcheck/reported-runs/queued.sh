#!/bin/sh
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/reported-runs/lib.sh
repo queued
cat >answer.sh <<S
: >"$tmp/began-\$1"
until [ -e "$tmp/go" ]; do sleep 0.1; done
echo answer
S
cat >proctor/proctor.yaml <<'Y'
project: queued
manifest: manifest.yaml
mutation: { mutants: mutants.yaml }
discovery: discovery.yaml
environment: { up: env/up.sh, down: env/down.sh, instances: { max: 2 } }
drivers: { cli: { official: cli, policy: { commands: { answer: { program: sh, args: [answer.sh], file_args: [], kind: observe, extra_args: 1 } } } } }
Y
printf 'specifications:\n  - { id: a, path: specs/a.yaml }\n  - { id: b, path: specs/b.yaml }\n' >proctor/manifest.yaml
echo '- { id: M-01, title: another answer, edits: [{ file: answer.sh, find: echo answer, replace: echo other }] }' >proctor/mutants.yaml
cat >proctor/discovery.yaml <<'Y'
version: 1
seeds: [1]
budget: { cases: 2, wall: 1m, shrink: 7 }
cases: [{ table: ONE-T01, domains: { n: { int: { min: 1, max: 9 } } } }]
differential: { reference: { environment_var: { BUILD: other } }, compare: [$.stdout_text], cases: [ONE-T01] }
Y
cat >proctor/specs/a.yaml <<'Y'
tables:
  - id: ONE-T01
    name: the answer
    steps: [{ id: read, do: cli.run, with: { command: answer, args: ["${row.n}"] }, timeout: 40s, expect: { equal: { $.exit_code: 0, $.stdout_text: "answer\n" } } }]
    columns: [case, n]
    rows: [[O-1, "1"]]
Y
cat >proctor/specs/b.yaml <<'Y'
scenarios: [{ id: TWO, name: the answer again, steps: [{ id: read, do: cli.run, with: { command: answer, args: [two] }, timeout: 40s, expect: { equal: { $.exit_code: 0, $.stdout_text: "answer\n" } } }] }]
Y
authoritative_binding
cat >>proctor/env/up.sh <<S
: >"$tmp/up-\$PROCTOR_INSTANCE"
while [ -e "$tmp/slow-up" ]; do sleep 0.1; done
S
commit base

start() {
	name=$1
	shift
	proctor "$@" --no-progress >"$tmp/$name.out" 2>"$tmp/$name.err" &
	echo $! >"$tmp/$name.pid"
}
waits() {
	n=0
	until grep -q ': waiting: ' "$tmp/$1.err"; do
		n=$((n + 1))
		if [ "$n" -gt 200 ] || ! kill -0 "$(cat "$tmp/$1.pid")" 2>/dev/null; then
			echo "$1 doesn't wait"
			return
		fi
		sleep 0.1
	done
	grep ': waiting: ' "$tmp/$1.err"
}
ends() {
	wait "$(cat "$tmp/$1.pid")"
	echo "$1: exit $?, said $(grep -c ': waiting: ' "$tmp/$1.err") times that it waits and $(grep -c ': the wait is over, after [0-9]' "$tmp/$1.err") that it is over, $(sed -n 's/^\(RESULT: [A-Z ]*\) (.*/\1/p' "$tmp/$1.out")"
}

start first run --instances 2
until_there "$tmp/began-1"
until_there "$tmp/began-two"
start second run
waits second
start rehearsed run --authoritative --rehearse --base HEAD --report "$tmp/report.json"
waits rehearsed
start mutants mutate
waits mutants
start campaign discover
waits campaign
echo 'who asked for a number is refused:'
say 'run --instances 1' 'none of 1 to 2 is free|instances 1 and 2 are held by another run|RESULT: [A-Z]+' env lines=3 proctor run --instances 1 --no-progress
say 'env up' 'none of 1 to 2 is free' proctor env up
for signal in INT TERM; do
	start "stopped-$signal" run
	waits "stopped-$signal" >/dev/null
	kill "-$signal" "$(cat "$tmp/stopped-$signal.pid")"
	ends "stopped-$signal"
	grep -hE '^ERROR ' "$tmp/stopped-$signal.out"
done
: >"$tmp/go"
echo 'once the first one ended:'
for name in first second rehearsed mutants campaign; do ends "$name"; done

proctor env up >/dev/null 2>&1 || exit 9
rm "$tmp/up-2"
: >"$tmp/slow-up"
proctor env up >/dev/null 2>&1 &
keeps=$!
until_there "$tmp/up-2"
echo 'one is kept up, and one becomes so:'
start third run
waits third
rm "$tmp/slow-up"
wait "$keeps"
ends third
grep -hoE 'none of 1 to 2 is free|instances 1 and 2 are kept up' "$tmp/third.out"
proctor env down >/dev/null 2>&1
