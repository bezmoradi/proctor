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
        write: { program: "true", kind: act, targets: [notes], extra_args: 1 }
        read: { program: cat, args: [proctor/env/notes.json], kind: observe, targets: [notes] }
environment: { up: env/up.sh, down: env/down.sh }
Y

later='any: { $.stdout_json.notes: { text: fixed-note, meta.kind: memo } }'
before() {
	cat >>proctor/specs/a.yaml <<Y
  - id: $1
    name: $1
    steps:
      - { id: before, do: app.run, with: { command: read }, expect: { equal: { \$.exit_code: 0${3:+, $3} }${2:+, $2} } }
      - { id: write, do: app.run, with: { command: write, args: [fixed-note] }, expect: { equal: { \$.exit_code: 0 } } }
      - { id: after, do: app.run, with: { command: read }, expect: { equal: { \$.exit_code: 0 }, $later } }
Y
}
list() {
	before "$1" "" "\$.stdout_json.notes: $2"
}
claims() {
	before "$1" "$2: { \$.stdout_json.notes: $3 }"
}

before another-field-only 'present: [$.stdout_json.title]'
list empty '[]'
list other-text '[{ text: other, meta: { kind: memo } }]'
list same-text-of-another-kind '[{ text: fixed-note, meta: { kind: letter } }]'
list same-text-without-a-kind '[{ text: fixed-note }]'
list the-same-note '[{ text: other, meta: { kind: memo } }, { text: fixed-note, meta: { kind: memo } }]'
list the-same-note-with-more '[{ text: fixed-note, meta: { kind: memo }, n: 1 }]'
list a-text-instead '""'
list a-list-of-this-run '[{ text: "${run.id}" }]'
claims none-of-it none '{ text: fixed-note }'
claims none-of-more none '{ text: fixed-note, n: 1 }'
claims none-of-another none '{ text: other }'
claims count-0-of-it count '{ where: { text: fixed-note, meta.kind: memo }, is: 0 }'
claims count-0-of-its-kind count '{ where: { meta.kind: memo }, is: 0 }'
claims count-0-of-more count '{ where: { text: fixed-note, n: 1 }, is: 0 }'
claims count-0-of-another count '{ where: { text: other }, is: 0 }'
claims count-1-of-it count '{ where: { text: fixed-note }, is: 1 }'
judged FIX-05
