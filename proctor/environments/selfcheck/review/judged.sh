#!/bin/sh
here=$(pwd)
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/review/lib.sh
lab() {
	repo "$1"
	mkdir -p proctor/drivers/lists
	sed -e "s#^FIRST = .*#FIRST = '$2'#" -e "s#^SLOW = .*#SLOW = '$3'#" "$here/proctor/environments/selfcheck/review/lists.py" >proctor/drivers/lists/driver.py
	cat >proctor/proctor.yaml <<'Y'
project: review-judged
manifest: manifest.yaml
drivers:
  lists: { command: [python3, driver.py], operations: { read: observe }, policy: {} }
environment: { up: env/up.sh, down: env/down.sh }
Y
}

never() {
	cat >>proctor/specs/a.yaml <<Y
  - id: $1
    name: $1
    steps:
      - { id: s, do: lists.read, with: { what: $2 }, never: { for: 200ms, every: 100ms }, expect: { $3 } }
Y
}

lab never '' ''
echo 'scenarios:' >proctor/specs/a.yaml
some='contains: { "$.items[?@.kind==\"note\"].value_text": { some: SECRET } }'
some=$(printf '%s' "$some" | sed 's/\\"/'"'"'/g')
never N-1 whole "$some"
never N-2 cut "$some"
never N-3 partial "$some"
never N-4 whole 'any: { $.items: { $.value_text: SECRET } }'
never N-5 cut 'any: { $.items: { $.value_text: the start and more } }'
never N-6 cut 'any: { $.items: { $.value_text: SECRET } }'
never N-7 partial 'any: { $.items: { $.value_text: SECRET } }'
never N-8 whole 'present: ["$.items[4]"]'
never N-9 partial 'present: ["$.items[4]"]'
more='equal: { "$.items[?@.value_text==%s].kind": note }'
never N-10 cut "$(printf "$more" "'the start and more'")"
never N-11 cut "$(printf "$more" "'the end'")"
never N-12 twins "$(printf "$more" "'the start and more'")"
never N-13 whole "$(printf "$more" "'hello'")"
lines=30 say never '^(PASS|FAIL|ERROR) +N-[0-9]+|because .*, so never|^RESULT: [A-Z]+' proctor run --no-progress

lab restart "$tmp/first" ''
cat >proctor/specs/a.yaml <<'Y'
scenarios:
  - id: C-1
    name: the driver crashes
    steps: [{ id: s, do: lists.read, with: { what: crash }, expect: { present: [$.first] } }]
  - id: C-2
    name: the driver came back with another redact list
    steps: [{ id: s, do: lists.read, with: { what: names }, expect: { equal: { $.first: nothing } } }]
Y
lines=9 say restart '^(PASS|FAIL|ERROR|NOT_RUN) +C-[0-9]|its hello or operations differ from the first start.s|got "ALPHAVALUE"' proctor run --no-progress

lab keys '' ''
cat >proctor/specs/a.yaml <<'Y'
scenarios:
  - id: K-1
    name: two keys with one name
    steps:
      - { id: a, do: lists.read, with: { what: whole }, expect: { present: [$.items] }, save: { one: "$.items[0].kind", two: "$.items[1].kind" } }
      - { id: b, do: lists.read, with: { what: map, map: { "${one}": 1, "${two}": 2 } }, expect: { equal: { $.keys: [note] } } }
Y
say same-keys '^(PASS|FAIL|ERROR|INVALID) +K-[0-9]|the keys .* are all "note" once their references are filled in' proctor run --no-progress

lab slow '' "$tmp/slowly"
printf '#!/bin/sh\n: >"%s/slowly"\nprintf "environment: review\\n" >"$PROCTOR_INSTANCE_DIR/binding.yaml"\n' "$tmp" >proctor/env/up.sh
printf '#!/bin/sh\ndate +%%s >"%s/downed"\n' "$tmp" >proctor/env/down.sh
cat >proctor/specs/a.yaml <<'Y'
scenarios:
  - id: S-1
    name: never reached
    steps: [{ id: s, do: lists.read, with: { what: whole }, expect: { present: [$.items] } }]
Y
began=$(date +%s)
say interrupted 'driver lists|ABORTED|RESULT: [A-Z]+' timeout -s INT 4 proctor run --no-progress
[ "$(($(cat "$tmp/downed") - began))" -lt 10 ] && echo "interrupted: down ran at once" || echo "interrupted: down waited for the driver"
