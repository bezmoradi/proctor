#!/bin/sh
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/review/lib.sh
repo elsewhere
cat >answer.sh <<S
word=hello
limit=3
stops=no
if [ "\$1 \$stops" = "count yes" ]; then
	kill -TERM "\$(cat "$tmp/pid")"
	sleep 40
fi
echo "{ \"word\": \"\$word\", \"limit\": \$limit, \"count\": 5 }"
S
cat >proctor/proctor.yaml <<'Y'
project: elsewhere
manifest: manifest.yaml
mutation: { mutants: mutants.yaml }
environment: { up: env/up.sh, down: env/down.sh }
drivers: { cli: { official: cli, policy: { commands: { answer: { program: sh, args: [answer.sh], file_args: [], kind: observe, targets: [word, count], extra_args: 1 } } } } }
Y
cat >proctor/mutants.yaml <<'Y'
- { id: M-01, title: the named scenario passes, killed_by: [A-2], edits: [{ file: answer.sh, find: hello, replace: bye }] }
- { id: M-02, title: the named scenario ends ERROR, killed_by: [A-2], edits: [{ file: answer.sh, find: hello, replace: bye }, { file: answer.sh, find: limit=3, replace: "limit='\"none\"'" }] }
- { id: M-03, title: the named scenario is interrupted, killed_by: [A-2], edits: [{ file: answer.sh, find: hello, replace: bye }, { file: answer.sh, find: stops=no, replace: stops=yes }] }
- { id: M-04, title: a mutant after the interrupt, edits: [{ file: answer.sh, find: hello, replace: bye }] }
Y
cat >proctor/specs/a.yaml <<'Y'
scenarios:
  - id: A-1
    name: the word
    steps:
      - { id: read, do: cli.run, with: { command: answer, args: [word] }, expect: { equal: { $.exit_code: 0, $.stdout_json.word: hello } } }
  - id: A-2
    name: the count
    steps:
      - { id: read, do: cli.run, with: { command: answer, args: [count] }, timeout: 30s, expect: { equal: { $.exit_code: 0 }, present: [$.stdout_json.limit] }, save: { limit: $.stdout_json.limit } }
      - { id: over, do: cli.run, with: { command: answer, args: [count] }, timeout: 30s, expect: { equal: { $.exit_code: 0 }, at_least: { $.stdout_json.count: "${limit}" } } }
Y
judge() {
	sh -c 'echo $$ >"$1" && shift && exec "$@"' sh "$tmp/pid" proctor mutate --no-progress --mutants "$1" >"$tmp/shown" 2>&1
	echo "$1: exit $?"
	sed -n -E 's/^  (M-0[0-9]) +([a-z_]+) .*  (.*)$/\1 \2 \3/p; s/^  (M-0[0-9]) +(not_run) .*/\1 \2/p; s/^(Mutants: .*)   \(.*/\1/p' "$tmp/shown"
}
judge M-01
judge M-02
judge M-03,M-04
