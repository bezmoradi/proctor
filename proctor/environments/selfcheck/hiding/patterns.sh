#!/bin/sh
. proctor/environments/selfcheck/hiding/lib.sh

long=$(printf '%01025d' 1)
rules() {
	cat <<Y
$1- { name: fine, pattern: "ord-[0-9]+" }
$1- { name: optional, pattern: "[0-9]*" }
$1- { name: either, pattern: "ord|" }
$1- { name: open, pattern: "(ord" }
$1- { name: ahead, pattern: "ord(?=-)" }
$1- { name: long, pattern: "$long" }
$1- { name: fine, pattern: "x" }
$1- { name: Upper, pattern: "x" }
$1- { name: nothing }
Y
}
config patterns 'look: { program: "true", kind: observe }' <<Y
app_logs:
  approved:
    fields: [item]
    scrub:
$(rules '      ')
      - { name: unlisted, field: other }
transcripts:
  scrub:
$(rules '    ')
    - { name: everything, path: $ }
    - { name: unread, path: "$.a[" }
Y
cat >proctor/specs/a.yaml <<'Y'
scenarios:
  - id: KEEP-1
    name: what a transcript and a log keep
    transcript: true
    approved_log: true
    steps: [{ id: look, do: cli.run, with: { command: look }, expect: { equal: { $.exit_code: 0 } } }]
Y
commit base
proctor validate >"$tmp/said" 2>&1
echo "exit $?"
grep -E '^INVALID +(ALG|TRN)' "$tmp/said" | tr -s ' '
