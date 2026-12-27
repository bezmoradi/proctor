#!/bin/sh
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/review/lib.sh
repo learned
cat >answer.sh <<'S'
part=value
limit=3
key=base-value-1
count=5
echo "{ \"limit\": $limit, \"key\": \"$key\", \"count\": $count }"
S
cat >proctor/proctor.yaml <<'Y'
project: learned
manifest: manifest.yaml
mutation: { mutants: mutants.yaml }
environment: { up: env/up.sh, down: env/down.sh }
drivers: { cli: { official: cli, policy: { commands: { answer: { program: sh, args: [answer.sh], file_args: [], kind: observe } } } } }
Y
cat >proctor/mutants.yaml <<'Y'
- { id: M-01, title: the limit is a text, edits: [{ file: answer.sh, find: "limit=3", replace: "limit='\"'$part-of-another'\"'" }] }
- { id: M-02, title: the key is that text, edits: [{ file: answer.sh, find: base-value-1, replace: $part-of-another }, { file: answer.sh, find: "count=5", replace: "count=1" }] }
Y
cat >proctor/specs/a.yaml <<'Y'
scenarios:
  - id: A-1
    name: the limit
    steps:
      - { id: read, do: cli.run, with: { command: answer }, expect: { equal: { $.exit_code: 0 }, present: [$.stdout_json.limit] }, save: { limit: $.stdout_json.limit } }
      - { id: over, do: cli.run, with: { command: answer }, expect: { equal: { $.exit_code: 0 }, at_least: { $.stdout_json.count: "${limit}" } } }
  - id: A-2
    name: the key
    steps:
      - { id: read, do: cli.run, with: { command: answer }, expect: { equal: { $.exit_code: 0 }, present: [$.stdout_json.key] }, save: { key: { from: $.stdout_json.key, secret: true } } }
Y
proctor mutate --report "$tmp/report.json" >"$tmp/shown" 2>"$tmp/progress"
echo "mutate: exit $?"
sed -n 's/^proctor mutate: \[1\/2\] M-01 *error *[0-9.]*s  /progress: /p' "$tmp/progress"
sed -n 's/^ *first error: /terminal: /p' "$tmp/shown"
for file in progress shown report.json; do
	echo "$file: $(grep -c value-of-another "$tmp/$file") lines show the secret"
done
