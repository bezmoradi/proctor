#!/bin/sh
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/reported-runs/lib.sh

repo table
config
cat >proctor/specs/a.yaml <<'Y'
tables:
  - id: T-1
    name: a table
    columns: [case, n]
    rows:
      - [one, "1"]
      - [two, "2"]
    steps:
      - { id: s, do: cli.run, with: { command: look, args: ["${row.n}"] }, expect: { equal: { $.exit_code: 0 }, matches: { $.stdout_text: "1\n|2\n" } } }
Y
commit base
lines=4
say case 'RESULT: [A-Z]+.*|no scenario.*' proctor run --brief --only T-1/one --report "$tmp/r.json"
say plain 'RESULT: [A-Z]+.*|no scenario.*' proctor run --brief --only two
say other-case 'did you mean [^;]*' proctor run --brief --only t-1/ONE
say unknown 'T-1/three' proctor run --brief --only T-1/three
say show '^PASS +table T-1 case one|T-1/one' proctor report show T-1/one "$tmp/r.json"
