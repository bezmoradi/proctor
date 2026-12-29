#!/bin/sh
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/review/lib.sh
repo named
: >"$tmp/note"
echo "kept=$tmp/note" >answer.sh
cat >>answer.sh <<'A'
word=hello
limit=3
count=5
[ "$1" = read ] || echo "$2" >"$kept"
echo "{ \"word\": \"$word\", \"limit\": $limit, \"count\": $count, \"note\": \"$(cat "$kept")\" }"
A
cat >proctor/proctor.yaml <<'Y'
project: named
manifest: manifest.yaml
mutation: { mutants: mutants.yaml }
environment: { up: env/up.sh, down: env/down.sh }
drivers:
  cli:
    official: cli
    policy:
      commands:
        read: { program: sh, args: [answer.sh, read], file_args: [], kind: observe, targets: [note] }
        write: { program: sh, args: [answer.sh, write], file_args: [], kind: act, targets: [note], extra_args: 1 }
Y
cat >proctor/specs/a.yaml <<'Y'
scenarios:
  - id: A-1
    name: the word, then the numbers
    steps:
      - { id: word, do: cli.run, with: { command: read }, expect: { equal: { $.exit_code: 0, $.stdout_json.word: hello } }, save: { limit: $.stdout_json.limit } }
      - { id: numbers, do: cli.run, with: { command: read }, expect: { equal: { $.exit_code: 0, $.stdout_json.limit: 3 }, at_least: { $.stdout_json.count: 5 } } }
      - { id: saved, do: cli.run, with: { command: read }, expect: { equal: { $.exit_code: 0 }, at_least: { $.stdout_json.count: "${limit}" } } }
      - { id: wrong, do: cli.run, with: { command: read }, never: { for: 200ms, every: 100ms }, expect: { equal: { $.exit_code: 0, $.stdout_json.limit: 9 }, present: [$.stdout_json.word] } }
  - id: A-2
    name: a note is kept
    steps:
      - { id: before, do: cli.run, with: { command: read }, expect: { equal: { $.exit_code: 0, $.stdout_json.word: hello } } }
      - { id: write, do: cli.run, with: { command: write, args: ["${run.id}"] }, expect: { equal: { $.exit_code: 0 } } }
      - { id: after, do: cli.run, with: { command: read }, expect: { equal: { $.exit_code: 0, $.stdout_json.note: "${run.id}" } } }
Y
word='{ file: answer.sh, find: hello, replace: bye }'
limit='{ file: answer.sh, find: limit=3, replace: limit=4 }'
count='{ file: answer.sh, find: count=5, replace: count=4 }'
numbers='{ scenario: A-1, step: numbers, check: equal $.stdout_json.limit }'
cat >proctor/mutants.yaml <<Y
- { id: M-01, title: the named check fails, killed_by: [$numbers], edits: [$limit] }
- { id: M-02, title: an earlier step fails and so does the named check, killed_by: [$numbers], edits: [$word, $limit] }
- { id: M-03, title: another step fails, killed_by: [$numbers], edits: [$word] }
- { id: M-04, title: another check of the named step fails, killed_by: [$numbers], edits: [$count] }
- { id: M-05, title: any check of the named step will do, killed_by: [{ scenario: A-1, step: numbers }], edits: [$count] }
- { id: M-06, title: the scenario alone, killed_by: [A-1], edits: [$word] }
- { id: M-07, title: the named step never runs, killed_by: [{ scenario: A-1, step: saved }], edits: [$word] }
- { id: M-08, title: the act before the named step is skipped, killed_by: [{ scenario: A-2, step: after }], edits: [$word] }
- { id: M-09, title: one of two is enough, killed_by: [{ scenario: A-2, step: after }, $numbers], edits: [$word, $limit] }
Y
proctor mutate --no-progress --report "$tmp/report.json" >"$tmp/shown" 2>&1
code=$?
echo "exit $code"
[ "$code" -ne 3 ] || cat "$tmp/shown"
sed -n -e '/^  M-01/,/^RESULT/p' "$tmp/shown" | sed -E 's/   \(([0-9]+m)?[0-9.]+(s|ms)\)$//'
echo "== report"
tr -d ' \n' <"$tmp/report.json" | grep -oE '"killed_by":\[[^]]*\]' | awk '!seen[$0]++'
proctor mutants html "$tmp/report.json" --out "$tmp/html" >/dev/null || exit 9
sed -n 's/.*<dt>Meant to be caught by<\/dt>//p' "$tmp"/html/file-0001.html | awk '!seen[$0]++'
echo "== named wrongly"
cat >proctor/mutants.yaml <<Y
- { id: M-01, title: no such step, killed_by: [{ scenario: A-1, step: number }], edits: [$limit] }
- { id: M-02, title: no such check, killed_by: [{ scenario: A-1, step: numbers, check: \$.stdout_json.limit }], edits: [$limit] }
- { id: M-03, title: a check of a never step, killed_by: [{ scenario: A-1, step: wrong, check: equal \$.stdout_json.limit }], edits: [$limit] }
- { id: M-04, title: a step of a scenario named alone, killed_by: [$numbers, A-1], edits: [$limit] }
- { id: M-05, title: one check twice, killed_by: [$numbers, $numbers], edits: [$limit] }
- { id: M-06, title: no such scenario, killed_by: [{ scenario: A-9, step: numbers }], edits: [$limit] }
Y
proctor validate | grep MUT-01
cat >proctor/mutants.yaml <<Y
- { id: M-01, title: no step, killed_by: [{ scenario: A-1 }], edits: [$limit] }
- { id: M-02, title: another key, killed_by: [{ scenario: A-1, step: numbers, claim: 1 }], edits: [$limit] }
- { id: M-03, title: a list, killed_by: [[A-1]], edits: [$limit] }
Y
proctor validate | grep MUT-01
