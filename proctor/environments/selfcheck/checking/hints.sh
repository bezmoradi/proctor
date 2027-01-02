#!/bin/sh
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/review/lib.sh
repo hints
cat >proctor/proctor.yaml <<'Y'
project: hints
manifest: manifest.yaml
environment: { up: env/up.sh, down: env/down.sh }
drivers: { cli: { official: cli, policy: { commands: { say: { program: echo, args: [], kind: observe, extra_args: 2 } } } } }
Y
warned() {
	echo "== $1"
	cat >proctor/specs/a.yaml
	proctor validate >"$tmp/said" 2>&1
	code=$?
	grep '^WARNING' "$tmp/said" | sed 's/^WARNING  *//; s/ proctor\/specs\/a.yaml://'
	echo "exit $code"
}
warned "a word of the scenario's own id" <<'Y'
scenarios:
  - id: READ-cancelled-while-reading
    name: words of its id
    steps:
      - { id: before, do: cli.run, with: { command: say, args: [ready] }, expect: { equal: { $.exit_code: 0 }, contains: { $.stdout_text: reading } } }
      - { id: echoes, do: cli.run, with: { command: say, args: ["${run.id}"] }, expect: { equal: { $.exit_code: 0 }, contains: { $.stdout_text: [cancelled, answer, "${run.id}"] } } }
      - { id: later, do: cli.run, with: { command: say, args: [denied] }, eventually: { within: 2s, every: 100ms }, expect: { equal: { $.exit_code: 0 }, contains: { $.stdout_text: while } } }
      - { id: never, do: cli.run, with: { command: say, args: [denied] }, never: { for: 1s, every: 200ms }, expect: { equal: { $.exit_code: 0 }, contains: { $.stdout_text: cancelled } } }
      - { id: another, do: cli.run, with: { command: say, args: [denied] }, expect: { equal: { $.exit_code: 0 }, contains: { $.stdout_text: Cancelled }, excludes: { $.stdout_text: while } } }
tables:
  - id: ROWS-T01
    name: a table's rows share the first row's id
    steps: [{ id: see, do: cli.run, with: { command: say, args: ["${run.id}", "${row.word}"] }, expect: { equal: { $.exit_code: 0 }, contains: { $.stdout_text: "${row.word}" } } }]
    columns: [case, word]
    rows: [[ROW-stopped, apple], [ROW-second, stopped], [ROW-third, second]]
Y
