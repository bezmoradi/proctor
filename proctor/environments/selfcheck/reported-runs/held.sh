#!/bin/sh
tmp=$(mktemp -d) || exit 9
script=$PWD/proctor/environments/selfcheck/reported-runs/held.py
. proctor/environments/selfcheck/review/lib.sh
repo held
echo 'echo answer' >answer.sh
cat >proctor/proctor.yaml <<'Y'
project: held
manifest: manifest.yaml
mutation: { mutants: mutants.yaml }
environment: { up: env/up.sh, down: env/down.sh }
drivers: { cli: { official: cli, policy: { commands: { answer: { program: sh, args: [answer.sh], file_args: [], kind: observe } } } } }
Y
echo '- { id: M-01, title: another answer, edits: [{ file: answer.sh, find: echo answer, replace: echo other }] }' >proctor/mutants.yaml
cat >proctor/specs/a.yaml <<'Y'
scenarios:
  - id: A-1
    name: the answer
    steps: [{ id: read, do: cli.run, with: { command: answer }, expect: { equal: { $.exit_code: 0, $.stdout_text: "answer\n" } } }]
Y
commit base
say first '^RESULT: [A-Z]+' proctor run --no-progress
held() { python3 -I "$script" "$TMPDIR/proctor-instances/held" "$@"; }
held slots.lock SIGINT proctor run --no-progress
held slots.lock SIGTERM proctor mutate --no-progress
held slots.lock SIGINT proctor env up
held slots.lock SIGINT proctor env status
held checkouts.lock SIGINT proctor run --no-progress
held checkouts.lock SIGTERM proctor mutate --no-progress
