#!/bin/sh
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/review/lib.sh
repo rows
cat >answer.sh <<'S'
[ "$1 $2" != "drop two" ] || [ ! -e fails ] || exit 3
echo "$1 $2"
S
cat >proctor/proctor.yaml <<'Y'
project: rows
manifest: manifest.yaml
environment: { up: env/up.sh, down: env/down.sh }
drivers:
  cli:
    official: cli
    policy:
      commands:
        see-one: { program: sh, args: [answer.sh, see, one], file_args: [], kind: observe, targets: [one] }
        see-two: { program: sh, args: [answer.sh, see, two], file_args: [], kind: observe, targets: [two] }
        make-one: { program: sh, args: [answer.sh, make, one], file_args: [], kind: act, targets: [one] }
        drop-one: { program: sh, args: [answer.sh, drop, one], file_args: [], kind: act, destructive: true, targets: [one] }
        drop-two: { program: sh, args: [answer.sh, drop, two], file_args: [], kind: act, destructive: true, targets: [two] }
Y
cat >proctor/specs/a.yaml <<'Y'
scenarios:
  - id: M-1
    name: the setup's command
    steps:
      - { id: make, do: cli.run, with: { command: make-one }, expect: { equal: { $.exit_code: 0, $.stdout_text: "make one\n" } }, waive: { EXE-07: these commands change nothing here } }
tables:
  - id: W-1
    name: a waiver that names rows
    do: cli.run
    with: { command: "drop-${row.what}" }
    expect: { equal: { $.exit_code: 0, $.stdout_text: "drop ${row.what}\n" } }
    waive:
      EXE-07: these commands change nothing here
      EXE-09: { rows: [a, b], reason: these commands change nothing here }
    columns: [case, what]
    rows: [[a, one], [b, two]]
  - id: G-1
    name: a guard in an earlier row
    steps:
      - { id: see, do: cli.run, with: { command: "see-${row.sees}" }, expect: { equal: { $.exit_code: 0, $.stdout_text: "see ${row.sees}\n" } } }
      - { id: drop, do: cli.run, with: { command: "drop-${row.drops}" }, expect: { equal: { $.exit_code: 0, $.stdout_text: "drop ${row.drops}\n" } }, waive: { EXE-07: these commands change nothing here } }
    columns: [case, sees, drops]
    rows: [[c, one, one], [d, two, one]]
  - id: C-1
    name: a cleanup that undoes the setup in some rows
    setup:
      - { id: make, do: cli.run, with: { command: make-one }, expect: { equal: { $.exit_code: 0, $.stdout_text: "make one\n" } } }
    steps:
      - { id: look, do: cli.run, with: { command: "see-${row.drops}" }, expect: { equal: { $.exit_code: 0, $.stdout_text: "see ${row.drops}\n" } } }
    cleanup:
      - { id: tidy, do: cli.run, with: { command: "drop-${row.drops}" }, expect: { equal: { $.exit_code: 0 } } }
    columns: [case, drops]
    rows: [[e, one], [f, one], [g, two]]
Y
commit base
want='^(PASS|FAIL|ERROR) +[A-Z]-1|names row "[a-z]"|table [A-Z]-1 cleanup|that only step [a-z]+ of row [a-z]+ guards|select the row too|^RESULT: [A-Z]+'
lines=9
say validate "$want" proctor validate
say whole "$want" proctor run --no-progress
say row "$want" proctor run --no-progress --only W-1/a
say guarded "$want" proctor run --no-progress --only G-1/c
say unguarded "$want" proctor run --no-progress --only G-1/d
say alike "$want" proctor run --no-progress --only C-1/e,C-1/f
: >fails
say failing "$want" proctor run --no-progress --report "$tmp/report.json"
say again "$want" proctor run --no-progress --rerun-failed "$tmp/report.json"
