#!/bin/sh
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/review/lib.sh
repo late
cat >answer.sh <<'S'
part=value
if [ "$1" -gt 50 ]; then state=broken; else state=fine; fi
echo "{ \"note\": \"$part-of-another\", \"state\": \"$state $part-of-another\" }"
S
cat >proctor/proctor.yaml <<'Y'
project: late
manifest: manifest.yaml
discovery: discovery.yaml
environment: { up: env/up.sh, down: env/down.sh }
drivers: { cli: { official: cli, policy: { commands: { answer: { program: sh, args: [answer.sh], file_args: [], kind: observe, extra_args: 1 } } } } }
Y
cat >proctor/discovery.yaml <<'Y'
version: 1
seeds: [1]
budget: { cases: 5, wall: 1m, shrink: 8 }
cases:
  - { table: ONE-T01, domains: { n: { int: { min: 1, max: 100 } } } }
  - { table: TWO-T01, domains: { n: { int: { min: 1, max: 50 } } } }
Y
cat >proctor/specs/a.yaml <<'Y'
tables:
  - id: ONE-T01
    name: the state is fine
    steps:
      - { id: read, do: cli.run, with: { command: answer, args: ["${row.n}"] }, expect: { equal: { $.exit_code: 0 }, present: [$.stdout_json.note], matches: { $.stdout_json.state: "fine .*" } } }
    columns: [case, n]
    rows: [[O-1, "1"]]
  - id: TWO-T01
    name: the note is a secret
    steps:
      - { id: read, do: cli.run, with: { command: answer, args: ["${row.n}"] }, expect: { equal: { $.exit_code: 0 }, present: [$.stdout_json.note] }, save: { note: { from: $.stdout_json.note, secret: true } } }
    columns: [case, n]
    rows: [[T-1, "1"]]
Y
proctor discover --report "$tmp/report.json" >"$tmp/shown" 2>"$tmp/progress"
echo "discover: exit $?"
grep -oE '^RESULT: [A-Z ]+[A-Z]|broken [^" ]*' "$tmp/shown" | LC_ALL=C sort -u
for file in progress shown report.json; do
	echo "$file: $(grep -c value-of-another "$tmp/$file") lines show the secret"
done
