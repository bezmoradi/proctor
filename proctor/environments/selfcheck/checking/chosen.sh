#!/bin/sh
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/review/lib.sh
from=$PWD
repo chosen
export HOME="$tmp"
say='{ program: echo, args: [], kind: observe, extra_args: 1 }'
act='{ program: "true", args: [], kind: act, targets: [things], extra_args: 1 }'
settings() {
	cat >proctor/proctor.yaml <<Y
project: chosen
manifest: manifest.yaml
environment: { up: env/up.sh, down: env/down.sh }
drivers: { cli: { official: cli, policy: { commands: { say: $say, put: $act$1 } } } }
$2
Y
}
check() { echo "{ id: $1, do: cli.run, with: { command: say, args: [$2] }, expect: { equal: { \$.exit_code: 0 }, matches: { \$.stdout_text: '(?s)[a-z]+.*' } } }"; }
acted() { echo "{ id: $1, do: cli.run, with: { command: put, args: [$2] }, expect: { equal: { \$.exit_code: 0 } }, waive: { EXE-07: it changes nothing } }"; }
bare() { echo "{ id: $1, do: cli.run, with: { command: put, args: [$2] }, expect: { equal: { \$.exit_code: 0 } } }"; }
chosen() { printf 'scenarios:\n  - { id: good, name: chosen, setup: [%s], steps: [%s, %s], cleanup: [%s] }\n' "$(bare before "$1")" "$(check see "$2")" "$(acted now a)" "$(bare after "$3")" >proctor/specs/good.yaml; }
other() { printf 'scenarios:\n  - { id: other, name: not chosen, steps: [%s] }\n' "$1" >proctor/specs/other.yaml; }
printf 'specifications:\n  - { id: goods, path: specs/good.yaml }\n  - { id: others, path: specs/other.yaml }\n  - { id: rows, path: specs/rows.yaml }\n' >proctor/manifest.yaml
rows() {
	cat >proctor/specs/rows.yaml <<Y
tables:
  - id: words
    name: words
    steps: [{ id: see, do: cli.run, with: { command: say, args: "\${row.words}" }, expect: { equal: { \$.exit_code: 0 }, matches: { \$.stdout_text: '(?s)[a-z]+.*' } } }]
    columns: [case, words]
    rows: [[short, [a]], [long, [$1]]]
Y
}
shown() {
	echo "== $1"
	shift
	proctor "$@" >"$tmp/said" 2>&1
	code=$?
	sed -nE 's/^(INVALID|RESULT:|Selection:|PASS|FAIL|ERROR) +/\1 /p' "$tmp/said" | sed -E 's/ +\([0-9.]+m?s\)$//' | sed "s#$from#REPO#" | cut -c 1-190
	echo "exit $code"
}
run() {
	label=$1
	shift
	shown "$label" run --instances 1 --no-progress "$@"
}
settings "" ""
chosen a a a
rows b
other "$(check see "one, two")"
run "a mistake that only the driver finds, in a scenario that isn't chosen" --only good
run "the same with the failed ones of a report" --rerun-failed "$from/proctor/environments/selfcheck/checking/chosen.json"
run "the same with a row of a table" --only words/short
run "the same scenario, chosen" --only good,other
run "every scenario"
chosen "a, b" a a
run "the mistake in the setup of the chosen one" --only good
chosen a a "a, b"
run "the mistake in its cleanup" --only good
chosen a a a
rows "b, c"
run "the mistake in another row of the chosen one's table" --only words/short
rows b
settings "" "invariants: [$(check still "one, two")]"
run "the mistake in an invariant" --only good
settings "" "fixtures: { steps: [$(bare made "one, two")] }"
run "the mistake in a fixture" --only good
settings ", rest: $say" ""
other "$(check see one)"
run "an entry of the policy that no step uses" --only good
run "the same with every scenario"
settings "" ""
other ""
run "a mistake that needs no driver, in a scenario that isn't chosen" --only good
