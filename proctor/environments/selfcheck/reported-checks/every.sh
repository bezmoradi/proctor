#!/bin/sh
here=$(pwd)
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/review/lib.sh

repo ledger
mkdir proctor/environments "$tmp/state"
cp "$here/proctor/environments/selfcheck/reported-checks/ledger.sh" proctor/environments/ledger.sh
cat >proctor/env/up.sh <<Y
#!/bin/sh
printf 'environment: ledger\ndrivers: { app: { values: { LEDGER: "$tmp/state", SLOW: "%s" } } }\n' "\${SLOW:-0}" >"\$PROCTOR_INSTANCE_DIR/binding.yaml"
Y
cat >proctor/proctor.yaml <<'Y'
project: reported-every
manifest: manifest.yaml
discovery: discovery.yaml
environment: { up: env/up.sh, down: env/down.sh }
drivers:
  app:
    official: cli
    policy:
      defaults: { env: [LEDGER, SLOW] }
      commands:
        sum: { program: sh, args: [proctor/environments/ledger.sh, sum], kind: observe, extra_args: 2 }
        read: { program: sh, args: [proctor/environments/ledger.sh], kind: observe, targets: [ledger], extra_args: 2 }
        wipe: { program: sh, args: [proctor/environments/ledger.sh, wipe], kind: act, targets: [ledger], extra_args: 1 }
Y
cat >proctor/specs/a.yaml <<'Y'
tables:
  - id: SUM
    name: every sum is right
    do: app.run
    with: { command: sum, args: ["${row.op}", "${row.n}"] }
    expect: { equal: { $.exit_code: 0, $.stdout_text: "right\n" } }
    columns: [case, op, n]
    rows: [[R-1, add, "0"]]
scenarios:
  - id: LEDGER
    name: an edit is kept
    steps:
      - { id: edit, do: app.run, with: { command: read, args: [edit, "${run.id}"] }, expect: { equal: { $.exit_code: 0, $.stdout_text: "kept\n" } } }
      - { id: close, do: app.run, with: { command: read, args: [close, "${run.id}"] }, expect: { equal: { $.exit_code: 0, $.stdout_text: "kept\n" } } }
      - { id: open, do: app.run, with: { command: read, args: [open, "${run.id}"] }, expect: { equal: { $.exit_code: 0 }, present: [$.stdout_json.id] }, save: { opened: $.stdout_json.id } }
      - { id: list, do: app.run, with: { command: read, args: [list, "${opened}"] }, expect: { equal: { $.exit_code: 0, $.stdout_text: "kept\n" } } }
    cleanup:
      - { id: wipe, do: app.run, with: { command: wipe, args: ["${run.id}"] }, expect: { equal: { $.exit_code: 0, $.stdout_text: "kept\n" } } }
Y
campaign() {
	label=$1
	cat >proctor/discovery.yaml <<Y
version: 1
seeds: $2
budget: { cases: $3, wall: $4, shrink: 0 }
$5
Y
	rm -f "$tmp/state/ran"
	lines=9 say "$label" "$6" proctor discover --no-progress
}
ran() {
	campaign "$@"
	[ ! -e "$tmp/state/ran" ] || echo "$label: $(grep -c . "$tmp/state/ran") ran, $(sort -u "$tmp/state/ran" | grep -c .) different"
}
sums='cases: [{ table: SUM, domains: { op: { enum: { values: [add, sub, mul] } }, n: { int: { min: 0, max: 3 } } } }]'
texts='cases: [{ table: SUM, domains: { op: { enum: { values: [add, sub, mul] } }, n: { text: { min: 1, max: 2, classes: [ascii] } } } }]'
lists='cases: [{ table: SUM, domains: { op: { enum: { values: [add] } }, n: { list: { of: { int: { min: -1, max: 1 } }, min: 0, max: 2 } } } }]'
orders='sequences: [{ id: orders, from: LEDGER, operations: [edit, close], length: { min: 1, max: 2 } }]'
saved='sequences: [{ id: saved, from: LEDGER, operations: [open, list, close], length: { min: 2, max: 2 } }]'
told='every possible [a-z]+: .*|all tried: .*|NOT all tried|a sample: .*|(gen|seq)-all-[0-9]+|^Found .* ran, [^;(]*[a-z0-9]|^Sequences found .* ran, [^;(]*[a-z0-9]'
for seed in 1 2 3; do ran "seed-$seed" "[$seed]" 12 1m "$sums" "$told"; done
ran two-seeds '[1, 2]' 6 1m "$sums" "$told"
ran one-over '[1]' 11 1m "$sums" "$told"
ran texts '[1]' 12 1m "$texts" "$told"
ran lists '[1]' 13 1m "$lists" "$told"
campaign orders '[1]' 6 1m "$orders" "$told"
campaign saved '[1]' 4 1m "$saved" "$told"
SLOW=0.4 campaign cut-short '[1]' 12 1s "$sums" 'NOT all tried|a sample: .*|all tried: .*|not every possible case of table SUM'
