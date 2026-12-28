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
        purge: { program: "true", kind: act, destructive: true, targets: [store], extra_args: 1 }
        drop: { program: "true", kind: act, destructive: true, targets: [logs], extra_args: 1 }
  disk:
    official: cli
    policy:
      commands:
        look: { program: echo, args: [seen], kind: observe, targets: [root/data] }
        look-below: { program: echo, args: [seen], kind: observe, targets: [root/data/config] }
        look-beside: { program: echo, args: [seen], kind: observe, targets: [root/other] }
  mirror:
    official: cli
    policy:
      commands:
        look: { program: echo, args: [seen], kind: observe, targets: [root/data] }
relations:
  - { act: { driver: app, target: config }, shows: [{ driver: disk, target: root/data }] }
  - { act: { driver: app, target: store/cache }, shows: [{ driver: disk, target: root/data }] }
  - { act: { driver: app, target: "logs/{}" }, shows: [{ driver: disk, target: root/data }] }
environment: { up: env/up.sh, down: env/down.sh }
Y

read_() {
	echo "      - { id: $1, do: $2.run, with: { command: $3 }, expect: { equal: { \$.exit_code: 0, \$.stdout_text: \"seen\\n\" } } }"
}
act() {
	echo "      - { id: act, do: app.run, with: { command: $1${2:+, args: [\"$2\"]} }, expect: { equal: { \$.exit_code: 0 } } }"
}
case_() {
	printf '  - id: %s\n    name: %s\n    steps:\n' "$1" "$1"
	shift
	"$@"
} >>proctor/specs/a.yaml
around() {
	read_ before "$1" "$2"
	act "$3" "${4:-}"
	read_ after disk look
}
late() {
	act wipe
	read_ after disk look
}

case_ relation-names-the-target around disk look wipe
case_ relation-names-a-target-above around disk look wipe cache
case_ relation-names-the-argument-too around disk look purge cache
case_ relation-names-another-argument around disk look purge other
case_ relation-names-any-one-segment around disk look drop old
case_ relation-names-one-segment-of-two around disk look drop old/deep
case_ read-below-what-the-relation-shows around disk look-below wipe
case_ read-of-another-target around disk look-beside wipe
case_ read-on-a-driver-no-relation-names around mirror look wipe
case_ read-only-after-the-act late
case_ target-of-this-run around mirror look drop '${run.id}'
judged EXE-09
