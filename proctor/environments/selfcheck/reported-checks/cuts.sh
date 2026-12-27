#!/bin/sh
here=$(pwd)
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/review/lib.sh
repo cuts
mkdir -p proctor/drivers/lists
cp "$here/proctor/environments/selfcheck/review/lists.py" proctor/drivers/lists/driver.py
cat >proctor/proctor.yaml <<'Y'
project: reported-cuts
manifest: manifest.yaml
drivers:
  lists: { command: [python3, driver.py], operations: { read: observe }, policy: {} }
environment: { up: env/up.sh, down: env/down.sh }
Y
check() {
	cat >>proctor/specs/a.yaml <<Y
  - { id: $1, name: $1, steps: [{ id: s, do: lists.read, with: { what: $2 }, ${4:-}expect: { $3 } }] }
Y
}
count() {
	printf 'count: { $.items: { where: { $.value_text: "%s" }, is: %s } }' "$1" "$2"
}
one_of() {
	printf '%s: { $.items: { $.value_text: "%s"%s } }' "$1" "$2" "${3:-}"
}
longer='the start and more'
never='never: { for: 200ms, every: 100ms }, '

echo 'scenarios:' >proctor/specs/a.yaml
check C-1 cut "$(one_of none "$longer")"
check C-2 cut "$(count 'the start' 1)"
check C-3 twins "$(count "$longer" 1)"
check C-4 cut "$(one_of any 'the start')"
check C-5 cut "$(one_of none 'the start')"
check C-6 cut 'excludes: { $.items: "and more" }'
check C-7 cut 'excludes: { $: "and more" }'
check C-8 cut "$(count "$longer" 1)" "$never"
check C-9 cut "$(one_of none "$longer")" "$never"
lines=60 say cut '^(PASS|FAIL|ERROR) +C-[0-9]+|so [a-z]+ on [^ ]+ can.t be judged|because .*, so never|^RESULT: [A-Z]+' proctor run --no-progress

echo 'scenarios:' >proctor/specs/a.yaml
check D-1 cut "$(one_of none 'the end')"
check D-2 cut "$(count 'the end' 1)"
check D-3 cut "$(count hello 1)"
check D-4 cut "$(one_of any hello)"
check D-5 cut "$(one_of none "$longer" ', $.kind: other')"
check D-6 cut "$(count "$longer" 2)"
check D-7 twins "$(one_of none "$longer")"
check D-8 cut 'excludes: { $.items: "start" }'
check D-9 cut 'excludes: { "$.items[0]": "and more" }'
check D-10 cut "$(count "$longer" 2)" "$never"
lines=60 say decided '^(PASS|FAIL|ERROR) +D-[0-9]+|so [a-z]+ on [^ ]+ can.t be judged|because .*, so never|^RESULT: [A-Z]+' proctor run --no-progress

echo 'scenarios:' >proctor/specs/a.yaml
check W-1 whole "$(one_of none "$longer")"
check W-2 whole "$(count hello 1)"
check W-3 whole "$(one_of any 'the start')"
check W-4 whole "$(count 'the start' 1)"
check W-5 whole 'excludes: { $: "and more" }'
check W-6 nodes 'excludes: { $.items: "and more" }'
lines=60 say whole '^(PASS|FAIL|ERROR) +W-[0-9]+|so [a-z]+ on [^ ]+ can.t be judged|^RESULT: [A-Z]+' proctor run --no-progress
