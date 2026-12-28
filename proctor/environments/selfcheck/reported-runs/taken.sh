#!/bin/sh
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/review/lib.sh
repo taken
echo 'echo answer' >answer.sh
cat >proctor/proctor.yaml <<'Y'
project: taken
manifest: manifest.yaml
mutation: { mutants: mutants.yaml }
discovery: discovery.yaml
environment: { up: env/up.sh, down: env/down.sh, instances: { max: 1 } }
drivers: { cli: { official: cli, policy: { commands: { answer: { program: sh, args: [answer.sh], file_args: [], kind: observe, extra_args: 1 } } } } }
Y
echo '- { id: M-01, title: another answer, edits: [{ file: answer.sh, find: echo answer, replace: echo other }] }' >proctor/mutants.yaml
cat >proctor/discovery.yaml <<'Y'
version: 1
seeds: [1]
budget: { cases: 2, wall: 1m, shrink: 7 }
cases: [{ table: ONE-T01, domains: { n: { int: { min: 1, max: 9 } } } }]
Y
cat >proctor/specs/a.yaml <<'Y'
tables:
  - id: ONE-T01
    name: the answer
    steps: [{ id: read, do: cli.run, with: { command: answer, args: ["${row.n}"] }, expect: { equal: { $.exit_code: 0, $.stdout_text: "answer\n" } } }]
    columns: [case, n]
    rows: [[O-1, "1"]]
Y
commit base
each() {
	for command in run mutate discover; do
		say "$1, $command" "$2" proctor "$command" --no-progress
	done
}
say first '^RESULT: [A-Z]+' proctor run --no-progress
lock=$TMPDIR/proctor-instances/taken/checkouts.lock
rm "$lock"
mkdir "$lock"
each "a lock that can't be opened" 'instance folders'
rmdir "$lock"
proctor env up >/dev/null 2>&1
each 'every instance number taken' 'instance 1 is kept up'
proctor env down --instance 1 >/dev/null 2>&1
