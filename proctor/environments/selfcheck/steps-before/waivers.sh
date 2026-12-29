#!/bin/sh
. proctor/environments/selfcheck/steps-before/lib.sh

cat >proctor/proctor.yaml <<'Y'
project: steps-before
manifest: manifest.yaml
drivers:
  app:
    official: cli
    policy:
      commands:
        wipe: { program: "true", kind: act, destructive: true, targets: [config], extra_args: 1 }
        look: { program: echo, args: [seen], kind: observe, targets: [config] }
environment: { up: env/up.sh, down: env/down.sh }
Y
echo 'tables:' >proctor/specs/a.yaml
table() {
	cat >>proctor/specs/a.yaml <<Y
  - id: $1
    name: $1
    columns: [case, what]
    rows: [[$1-one, $3], [$1-two, $4]]
    steps:
      - { id: wipe, do: app.run, with: { command: wipe, args: ["\${row.what}"] }, waive: { EXE-09: $2 }, expect: { equal: { \$.exit_code: 0 } } }
      - { id: look, do: app.run, with: { command: look }, expect: { equal: { \$.exit_code: 0, \$.stdout_text: "seen\n" } } }
Y
}
why='"only this suite uses the folder"'
table one-row-of-two "$why" a "'\${run.id}'"
table no-row "$why" "'\${run.id}-1'" "'\${run.id}-2'"
table names-the-row "{ rows: [names-the-row-one], reason: $why }" a "'\${run.id}'"
table names-the-wrong-row "{ rows: [names-the-wrong-row-two], reason: $why }" a "'\${run.id}'"
table names-both-rows "{ rows: [names-both-rows-one, names-both-rows-two], reason: $why }" a "'\${run.id}'"
table names-no-such-row "{ rows: [names-no-such-row-one, another], reason: $why }" a "'\${run.id}'"
judged EXE-09
