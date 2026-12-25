#!/bin/sh
here=$(pwd)
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/review/lib.sh

repo filters
cat >proctor/proctor.yaml <<'Y'
project: reported-filters
manifest: manifest.yaml
environment: { up: env/up.sh, down: env/down.sh }
drivers:
  cli:
    official: cli
    policy: { commands: { fact: { program: cat, args: [proctor/env/fact.json], kind: observe } } }
Y
printf '{"none":[],"items":[{"id":"a","text":"one"},{"id":"a","text":"two"},{"id":"b","text":"three"}]}\n' >proctor/env/fact.json
never() {
	cat >>proctor/specs/a.yaml <<Y
  - id: $1
    name: $1
    steps: [{ id: s, do: cli.run, with: { command: fact }, never: { for: 200ms, every: 100ms }, expect: { equal: { \$.exit_code: 0 }, $2 } }]
Y
}
echo 'scenarios:' >proctor/specs/a.yaml
never N-1 'absent: ["$.stdout_json.none[?@.id==\"a\"].flag"]'
never N-2 'absent: ["$.stdout_json.gone[?@.id==\"a\"].flag"]'
never N-3 'absent: ["$.stdout_json.items[?@.id==\"a\"].flag"]'
never N-4 'contains: { "$.stdout_json.items[?@.id==\"a\"].text": one }'
never N-5 'present: ["$.stdout_json.items[?@.id==\"a\"].text"]'
never N-6 'present: ["$.stdout_json.items[?@.id==\"z\"].text"]'
never N-7 'contains: { "$.stdout_json.items[?@.id==\"b\"].text": one }'
never N-8 'absent: ["$.stdout_json.items[?@.id==\"b\"].text"]'
lines=30 say never '^(PASS|FAIL|ERROR) +N-[0-9]|because .*, so never|^RESULT: [A-Z]+' proctor run --no-progress

repo chats
mkdir proctor/environments
cp "$here/proctor/environments/selfcheck/reported-checks/chat.py" proctor/env/chat.py
cat >proctor/environments/chat.yaml <<'Y'
version: 1
routes:
  - id: chat
    match: { path: /chat }
Y
proctor-sim ws --file proctor/environments/chat.yaml --addr 127.0.0.1:0 >"$tmp/ws.log" 2>&1 &
sim=$!
trap 'kill "$sim"; rm -rf "$tmp"' EXIT
tries=0
until port=$(sed -n 's/.*listening on ws:\/\/127\.0\.0\.1:\([0-9][0-9]*\).*/\1/p' "$tmp/ws.log") && [ -n "$port" ]; do
	tries=$((tries + 1))
	[ "$tries" -le 100 ] || { cat "$tmp/ws.log"; exit 9; }
	sleep 0.1
done
cat >proctor/env/up.sh <<Y
#!/bin/sh
printf 'environment: chats\ndrivers: { chat: { endpoint: "http://127.0.0.1:$port" } }\n' >"\$PROCTOR_INSTANCE_DIR/binding.yaml"
Y
cat >proctor/proctor.yaml <<Y
project: reported-chats
manifest: manifest.yaml
environment: { up: env/up.sh, down: env/down.sh }
drivers:
  cli:
    official: cli
    policy:
      commands:
        cut: { program: python3, args: [proctor/env/chat.py, "$port", "1005", crashed], kind: act, targets: [chat] }
        whole: { program: python3, args: [proctor/env/chat.py, "$port", "3", crashed], kind: act, targets: [chat] }
        twins: { program: python3, args: [proctor/env/chat.py, "$port", "1005", crashed, crashed], kind: act, targets: [chat] }
        three: { program: python3, args: [proctor/env/chat.py, "$port", "3", crashed, crashed], kind: act, targets: [chat] }
  chat: { official: fake, policy: { mode: ws, file: environments/chat.yaml } }
relations: [{ act: { driver: cli, target: chat }, shows: [{ driver: chat, target: routes }] }]
Y
chat() {
	cat >>proctor/specs/a.yaml <<Y
  - id: $1
    name: $1
    steps:
      - { id: mark, do: chat.received, expect: { present: [\$.last_seq] }, save: { mark: \$.last_seq } }
      - { id: send, do: cli.run, with: { command: $2 }, expect: { equal: { \$.exit_code: 0 } } }
      - { id: read, do: chat.received, with: { after: "\${mark}"$3 }, expect: { equal: { \$.count: 1 }$4 }${5:-} }
Y
}
echo 'scenarios:' >proctor/specs/a.yaml
last=', where: { "$.messages[-1].text": { contains: %s } }'
chat C-1 cut "$(printf "$last" ready)" ''
chat C-2 cut ', where: { "$.messages[0].text": { contains: ready } }' ''
chat C-3 cut ', where: { "$.messages[*].text": { contains: ready } }' ''
chat C-4 whole "$(printf "$last" crashed)" ''
chat C-5 cut '' ', contains: { "$.entries[0].messages[-1].text": ready }'
chat C-6 cut '' ', matches: { "$.entries[0].messages[-1].text": "re.*" }'
chat C-7 cut '' ', at_least: { "$.entries[0].messages[-1].bytes": 5 }'
chat C-8 cut '' ', present: ["$.entries[0].messages[-1].text"]'
chat C-9 cut '' ', contains: { "$.entries[0].messages[0].text": ready }'
chat C-10 whole '' ', contains: { "$.entries[0].messages[-1].text": crashed }'
chat C-11 cut '' ', any: { $.entries: { "$.messages[-1].text": ready } }'
chat C-12 cut '' ', keys: { "$.entries[0].messages[-1]": [type, bytes, text] }'
chat C-13 cut '' ', present: ["$.entries[0].messages[-1]"]'
chat C-14 cut '' ', any: { $.entries: { "$.messages[0].text": ready } }'
chat C-15 cut '' ', any: { $.entries: { "$.messages[-1].text": crashed } }'
chat C-16 cut '' ', contains: { "$.entries[0].messages[?@.type==\"text\"].text": { some: ready } }'
chat C-17 cut '' ', contains: { "$.entries[0].messages[?@.type==\"text\"].text": { some: crashed } }'
chat C-18 cut '' ', contains: { "$.entries[0].messages[?@.type==\"text\"].text": { each: ready } }'
chat C-19 whole '' ', contains: { "$.entries[0].messages[?@.text==\"crashed\"].text": crash }'
chat C-20 cut '' '' ', save: { last: "$.entries[0].messages[-1].text" }'
chat C-21 cut '' '' ', save: { first: "$.entries[0].messages[0].text" }'
chat C-22 whole '' '' ', save: { last: "$.entries[0].messages[-1].text" }'
cat >>proctor/specs/a.yaml <<'Y'
  - id: C-23
    name: C-23
    steps:
      - { id: mark, do: chat.received, expect: { present: [$.last_seq] }, save: { mark: $.last_seq } }
      - { id: send, do: cli.run, with: { command: cut }, expect: { equal: { $.exit_code: 0 } } }
      - { id: read, do: chat.received, with: { after: "${mark}", where: { "$.messages[-1].text": ready } }, expect: { present: ["$.entries[0]"] }, save: { last: "$.entries[-1].seq" } }
Y
chat C-24 twins '' ', any: { $.entries: { "$.messages[?@.text==\"crashed\"].type": text } }'
chat C-25 three '' ', any: { $.entries: { "$.messages[?@.text==\"crashed\"].type": text } }'
chat C-26 whole '' ', any: { $.entries: { "$.messages[?@.text==\"crashed\"].type": text } }'
chat C-27 twins '' '' ', save: { kind: "$.entries[0].messages[?@.text==\"crashed\"].type" }'
chat C-28 three '' '' ', save: { kind: "$.entries[0].messages[?@.text==\"crashed\"].type" }'
chat C-29 whole '' '' ', save: { kind: "$.entries[0].messages[?@.text==\"crashed\"].type" }'
lines=90 say chats '^(PASS|FAIL|ERROR) +C-[0-9]+|can.t save [^:]*: |so whether it is in scope can.t be told|, so [a-z_]+ on [^ ]+ can.t be judged|because .*, so never|^RESULT: [A-Z]+' proctor run --no-progress
