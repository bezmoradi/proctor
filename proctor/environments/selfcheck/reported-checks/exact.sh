#!/bin/sh
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/review/lib.sh

repo exact
cat >proctor/proctor.yaml <<'Y'
project: reported-exact
manifest: manifest.yaml
environment: { up: env/up.sh, down: env/down.sh }
drivers:
  app: { official: cli, policy: { commands: { print: { program: printf, args: ["%s\n"], kind: observe, extra_args: 1 } } } }
Y
cat >proctor/specs/a.yaml <<'Y'
scenarios:
  - id: SAME
    name: a number too large to work out is equal to itself
    steps:
      - { id: first, do: app.run, with: { command: print, args: ['{"n":1e10000000}'] }, expect: { equal: { $.exit_code: 0 }, present: [$.stdout_json.n] }, save: { n: $.stdout_json.n } }
      - { id: again, do: app.run, with: { command: print, args: ['{"n":10.0e9999999}'] }, expect: { equal: { $.exit_code: 0, $.stdout_json.n: "${n}" } } }
  - id: OTHER
    name: two such numbers that differ aren't
    steps:
      - { id: first, do: app.run, with: { command: print, args: ['{"n":1e10000000}'] }, expect: { equal: { $.exit_code: 0 }, present: [$.stdout_json.n] }, save: { n: $.stdout_json.n } }
      - { id: again, do: app.run, with: { command: print, args: ['{"n":1e10000001}'] }, expect: { equal: { $.exit_code: 0, $.stdout_json.n: "${n}" } } }
  - id: EDGE
    name: a number written on either side of what can be worked out is equal to itself
    steps:
      - { id: first, do: app.run, with: { command: print, args: ['{"n":10e1000000}'] }, expect: { equal: { $.exit_code: 0 }, present: [$.stdout_json.n] }, save: { n: $.stdout_json.n } }
      - { id: again, do: app.run, with: { command: print, args: ['{"n":1e1000001}'] }, expect: { equal: { $.exit_code: 0, $.stdout_json.n: "${n}" } } }
  - id: SECRETS
    name: two secrets that overlap in one text
    steps:
      - { id: one, do: app.run, with: { command: print, args: ["left-part-MIDDLE"] }, expect: { equal: { $.exit_code: 0 }, contains: { $.stdout_text: part } }, save: { one: { from: $.stdout_text, capture: "(\\S+)", secret: true } } }
      - { id: two, do: app.run, with: { command: print, args: ["MIDDLE-end"] }, expect: { equal: { $.exit_code: 0 }, contains: { $.stdout_text: end } }, save: { two: { from: $.stdout_text, capture: "(\\S+)", secret: true } } }
      - { id: both, do: app.run, with: { command: print, args: ["see left-part-MIDDLE-end here"] }, expect: { equal: { $.exit_code: 0, $.stdout_text: "nothing\n" } } }
Y
lines=10 say exact '^(PASS|FAIL|ERROR) +[A-Z]+|got "see .*' proctor run --no-progress
