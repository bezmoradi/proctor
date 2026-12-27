#!/bin/sh
here=$(pwd)
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/review/lib.sh

sims=
trap 'kill $sims; rm -rf "$tmp"' EXIT
lab() {
	repo "$1"
	mkdir proctor/environments
	cp "$here/proctor/environments/selfcheck/reported-checks/$4.py" proctor/env/send.py
	printf 'version: 1\nredact: { json_paths: [key] }\nroutes: [%s]\n' "$3" >proctor/environments/sim.yaml
	proctor-sim "$2" --file proctor/environments/sim.yaml --addr 127.0.0.1:0 >"$tmp/$1.log" 2>&1 &
	sims="$sims $!"
	tries=0
	until port=$(sed -n 's/.*listening on [a-z]*:\/\/127\.0\.0\.1:\([0-9][0-9]*\).*/\1/p' "$tmp/$1.log") && [ -n "$port" ]; do
		tries=$((tries + 1))
		[ "$tries" -le 100 ] || { cat "$tmp/$1.log"; exit 9; }
		sleep 0.1
	done
	cat >proctor/env/up.sh <<Y
#!/bin/sh
printf 'environment: lost\ndrivers: { sim: { endpoint: "http://127.0.0.1:$port" } }\n' >"\$PROCTOR_INSTANCE_DIR/binding.yaml"
Y
	cat >proctor/proctor.yaml <<Y
project: reported-$1
manifest: manifest.yaml
environment: { up: env/up.sh, down: env/down.sh }
drivers:
  cli:
    official: cli
    policy: { commands: { send: { program: python3, args: [proctor/env/send.py, "$port"], kind: act, extra_args: 4, targets: [sim] } } }
  sim: { official: fake, policy: { mode: $2, file: environments/sim.yaml } }
relations: [{ act: { driver: cli, target: sim }, shows: [{ driver: sim, target: routes }] }]
Y
}
lab chat ws '{ id: chat, match: { path: /chat } }' talk

began() {
	cat >>proctor/specs/a.yaml <<Y
  - id: $1
    name: $1
    steps:
      - { id: mark, do: sim.received, expect: { present: [\$.last_seq] }, save: { mark: \$.last_seq } }
Y
}
sent() { printf '      - { id: %s, do: cli.run, with: { command: send, args: [%s] }, expect: { equal: { $.exit_code: 0 } } }\n' "$1" "$2" >>proctor/specs/a.yaml; }
read_back() { printf '      - { id: read, do: sim.received, with: { after: "${mark}" }, %s }\n' "$1" >>proctor/specs/a.yaml; }
one() {
	began "$1"
	sent send "$2"
	read_back "$3"
}
whole='"json:x:small:1", "json:x:big:1"'
cut='"json:x:small:1", "json:x:big:70000"'
hidden='"json:x:small:1", "hidden:x:big:70000"'
plain='"json:x:small:1", "plain:note:70000"'
alone='"json:x:big:70000"'
x="\$.entries[0].messages[?@.json.id=='x']"
once="expect: { contains: { \"$x.json.k\": small } }"
each="expect: { contains: { \"$x.json.k\": { each: small } } }"
some="expect: { contains: { \"$x.json.k\": { some: small } } }"
any="expect: { any: { \$.entries: { \"\$.messages[?@.json.id=='x'].json.k\": small } } }"
save="expect: { equal: { \$.count: 1 } }, save: { k: \"$x.json.k\" }"
present="expect: { present: [\"$x\"] }"

echo 'scenarios:' >proctor/specs/a.yaml
one W-1 "$whole" "$once"
one W-2 "$whole" "$each"
one W-3 "$whole" "$some"
one W-4 "$whole" "$any"
one W-5 "$whole" "$save"
one W-6 "$whole" "$present"
lines=30 say whole '^(PASS|FAIL|ERROR) +W-[0-9]+|picks 2 of the 2|^RESULT: [A-Z]+' proctor run --no-progress

for kind in cut hidden; do
	case $kind in
	cut) sends=$cut ;;
	*) sends=$hidden ;;
	esac
	echo 'scenarios:' >proctor/specs/a.yaml
	one C-1 "$sends" "$once"
	one C-2 "$sends" "$each"
	one C-3 "$sends" "$some"
	one C-4 "$sends" "$any"
	one C-5 "$sends" "$save"
	one C-6 "$sends" "$present"
	one C-7 "$sends" "never: { for: 200ms, every: 100ms }, expect: { contains: { \"$x.json.k\": { some: big } } }"
	one C-8 "$alone" "never: { for: 200ms, every: 100ms }, expect: { contains: { \"$x.json.k\": { some: big } } }"
	lines=60 say "$kind" "^(PASS|FAIL|ERROR) +C-[0-9]+|@.json.id, which the filter [^ ]+ compares, was cut from it|can't save [^:]*: |so [a-z_]+ on [^ ]+ can't be judged|because .*, so never|^RESULT: [A-Z]+" proctor run --no-progress
	echo 'scenarios:' >proctor/specs/a.yaml
	one M-1 "$sends" 'expect: { equal: { "$.entries[0].truncated": true, "$.entries[0].messages[1].json_truncated": true }, keys: { "$.entries[0].messages[0]": [type, bytes, text, json] } }'
	lines=1 say "$kind-mark" '^(PASS|FAIL|ERROR|INVALID) +(M-1|EXE-11)' proctor run --no-progress
done

echo 'scenarios:' >proctor/specs/a.yaml
one K-1 "$plain" "$once"
one K-2 "$cut" "expect: { contains: { \"\$.entries[0].messages[?@.text=='note'].type\": { some: text } } }"
one K-3 '"plain:note:4", "json:x:big:70000"' "expect: { equal: { \"\$.entries[0].messages[?@.text=='note'].bytes\": 4 } }, save: { size: \"\$.entries[0].messages[?@.text=='note'].bytes\" }"
one K-4 '"plain:note:4", "json:x:big:70000"' "expect: { equal: { \"\$.entries[0].messages[?@.bytes==4].type\": text }, any: { \$.entries: { \"\$.messages[?@.bytes==4].text\": note } } }"
one K-5 "$cut" "expect: { contains: { \"\$.entries[0].messages[?@.json.id=='x' && @.type=='binary'].type\": { some: binary } } }"
one K-6 "$cut" "expect: { equal: { \"\$.entries[0].messages[?@.json.id=='x' && @.bytes==37].json.k\": small } }"
lines=30 say decided "^(PASS|FAIL|ERROR) +K-[0-9]+|picks none of|so [a-z_]+ on [^ ]+ can't be judged|^RESULT: [A-Z]+" proctor run --no-progress

two() {
	began "$1"
	sent one "$2"
	sent two "$3"
	read_back "$4"
}
every="\$.entries[?@.route=='chat'].messages"
echo 'scenarios:' >proctor/specs/a.yaml
two T-1 '"json:x:small:1"' "$cut" "expect: { contains: { \"${every}[?@.json.id=='x'].json.k\": { each: small } } }"
two T-2 '"json:x:small:1"' "$plain" "expect: { contains: { \"${every}[?@.json.id=='x'].json.k\": { each: small } } }"
two T-3 '"plain:ready:5"' '"many:ready:1000", "plain:crashed:7"' "expect: { contains: { \"${every}[?@.type=='text'].text\": { each: ready } } }"
two T-4 '"plain:ready:5"' '"many:ready:1000", "plain:crashed:7"' "expect: { contains: { \"${every}[?@.type=='text'].text\": { some: ready } } }"
two T-5 '"plain:ready:5"' '"many:ready:1000", "plain:crashed:7"' "never: { for: 200ms, every: 100ms }, expect: { contains: { \"${every}[?@.type=='text'].text\": { some: crashed } } }"
two T-6 '"json:x:small:1"' '"json:x:small:1", "json:x:small:1"' "expect: { contains: { \"${every}[?@.json.id=='x'].json.k\": { each: small } } }"
lines=30 say several "^(PASS|FAIL|ERROR) +T-[0-9]+|is a list the driver cut short|was cut from it|so [a-z_]+ on [^ ]+ can't be judged|because .*, so never|^RESULT: [A-Z]+" proctor run --no-progress

lab web http '{ id: put, match: { method: POST, path: /put }, respond: { json: {} } }' post
body="\$.entries[?@.body.id=='x'].method"
echo 'scenarios:' >proctor/specs/a.yaml
one H-1 '"1", "3000000"' "expect: { contains: { \"$body\": POST } }"
one H-2 '"1", "3000000"' "expect: { equal: { \$.count: 2 } }, save: { m: \"$body\" }"
one H-3 '"1"' "expect: { equal: { \$.count: 1 } }, save: { m: \"$body\" }"
one H-4 '"1", "3000000"' "expect: { equal: { \$.count: 2 } }, save: { m: \"\$.entries[?@.body_truncated==true].method\" }"
lines=30 say bodies "^(PASS|FAIL|ERROR) +H-[0-9]+|can't save [^:]*: |@.body.id, which the filter [^ ]+ compares, was cut from it|so [a-z_]+ on [^ ]+ can't be judged|^RESULT: [A-Z]+" proctor run --no-progress
