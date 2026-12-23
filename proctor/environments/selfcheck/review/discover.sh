#!/bin/sh
here=$(pwd)
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/review/lib.sh
campaign() {
	label=$1
	repo "$label"
	at=proctor/environments/selfcheck/$2
	rm -rf proctor
	mkdir -p "$at"
	cp -R "$here/$at/." "$at/"
	for script in "$at"/app/*.sh "$at"/env/*.sh; do
		change "${script#"$at"/}" "s#/tmp/discover-#$tmp/discover-#g"
	done
	commit campaign
}

change() {
	file=$1
	shift
	sed "$@" "$at/$file" >"$tmp/changed" && cat "$tmp/changed" >"$at/$file" || exit 9
}

campaign_run() {
	say "$label" "$1" proctor discover --no-progress -c "$at/proctor.yaml" --report "$tmp/found.json"
}

replay() {
	say "$label-replay" "$1" proctor discover --no-progress -c "$at/proctor.yaml" --replay "$tmp/found.json"
}

stores() {
	cat >"$at/app/store.sh" <<S
#!/bin/sh
d=$tmp/discover-left-state-\$1
case "\$2" in
add) if [ "\${3#--n=}" -gt 50 ]; then : >"\$d/leaked"; fi && echo ok ;;
state) if [ -e "\$d/leaked" ]; then echo leaked; else echo clean; fi ;;
ping) echo pong ;;
esac
S
	change proctor.yaml '/add]$/,/extra_args/{
s/kind: observe/kind: act/
s/extra_args: 1/&\
        ping:\
          program: sh\
          args: [proctor\/environments\/selfcheck\/discover-left-state\/app\/store.sh, "${instance.name}", ping]\
          kind: observe\
          targets: [store]\
          extra_args: 1/
}'
	cat >"$at/specs/store.yaml" <<'Y'
tables:
  - id: ADD-T01
    name: adding any number is accepted and leaves the store clean
    steps:
      - { id: ping, do: cli.run, with: { command: ping, args: [first] }, expect: { equal: { $.exit_code: 0, $.stdout_text: "pong\n" } } }
      - { id: add, do: cli.run, with: { command: add, args: ["--n=${row.n}"] }, expect: { equal: { $.exit_code: 0, $.stdout_text: "ok\n" } } }
      - { id: after, do: cli.run, with: { command: ping, args: ["--n=${row.n}"] }, expect: { equal: { $.exit_code: 0, $.stdout_text: "pong\n" } } }
    columns: [case, n]
    rows: [[A-101, 1]]
Y
}

export lines=5
result='^RESULT: [A-Z]+( [A-Z]+)*'
judged="case gen[^:]*: [a-z_]+|case seq[^:]*: [a-z_]+|wasn't judged|no longer [a-z]+|has no [a-z_]+|$result"

campaign invariant-unjudged discover-left-state
stores
campaign_run "$result"
change app/store.sh 's/echo pong/echo down/'
replay "$judged"

campaign invariant-gone discover-left-state
campaign_run "$result"
change proctor.yaml 's/id: clean/id: tidy/'
replay "$judged"

campaign log-gone discover-app-log
campaign_run "$result"
change proctor.yaml '/^app_logs/d'
printf '#!/bin/sh\nprintf "environment: review\\n" >"$PROCTOR_INSTANCE_DIR/binding.yaml"\n' >"$tmp/changed"
cat "$tmp/changed" >"$at/env/up.sh"
replay "$judged"

campaign save-moved discover-left-state
stores
cat >"$at/app/store.sh" <<'S'
#!/bin/sh
case "$2" in
add) echo ok ;;
state) echo clean ;;
ping) case $3 in --n=*) if [ "${3#--n=}" -gt 50 ]; then echo '{"id":"x"}'; else echo '{"id":"x","token":"y"}'; fi ;; *) echo pong ;; esac ;;
esac
S
change specs/store.yaml -e '/id: ping/s/first/"--n=${row.n}"/' -e '/id: ping/s/\$.stdout_text: "pong\\n" } } }/$.stdout_json.id: x } }, save: { tok: $.stdout_json.token } }/' -e '/id: after/s/--n=${row.n}/${tok}/'
campaign_run "$result"
change specs/store.yaml 's/save: { tok: \$.stdout_json.token }/save: { tok: $.stdout_json.id }/'
replay "$judged"

campaign difference-unjudged discover-differential-found
cat >"$at/app/shout.sh" <<'S'
#!/bin/sh
case "$1" in
first) echo READY ;;
put) echo "$2" >"$IMPL.word" && echo ok ;;
*) if [ "$IMPL" = x7trunc ]; then cut -c1-10 "$IMPL.word"; else cat "$IMPL.word"; fi 2>/dev/null | tr a-z A-Z ;;
esac
S
change proctor.yaml 's#^        shout:#        put:\
          program: sh\
          args: [proctor/environments/selfcheck/discover-differential-found/app/shout.sh, put]\
          kind: act\
          targets: [words]\
          extra_args: 1\
          env: [IMPL]\
&#'
cat >"$at/specs/shout.yaml" <<'Y'
tables:
  - id: DIF-T01
    name: a word is shouted back
    steps:
      - { id: ready, do: cli.run, with: { command: shout, args: [first] }, expect: { equal: { $.exit_code: 0, $.stdout_text: "READY\n" } } }
      - { id: put, do: cli.run, with: { command: put, args: ["${row.word}"] }, expect: { equal: { $.exit_code: 0, $.stdout_text: "ok\n" } } }
      - { id: shout, do: cli.run, with: { command: shout, args: ["${row.word}"] }, expect: { equal: { $.exit_code: 0 }, matches: { $.stdout_text: "[^a-z\n]*\n" } } }
    columns: [case, word]
    rows: [[D-001, abc]]
Y
campaign_run "$result"
change app/shout.sh 's/echo READY/echo DOWN/'
replay "$judged"

campaign path-not-compared discover-differential-found
campaign_run "$result"
change discovery.yaml 's/compare: .*/compare: [$.exit_code]/'
replay "$judged"

campaign model-read discover-model
change specs/kv.yaml '/id: get/,/expect:/s/equal: { \$.exit_code: 0, \$.stdout_json.value: [^}]* }/equal: { $.exit_code: 0 }, at_least: { $.stdout_json.value: 1 }/'
campaign_run "$result"
replay "$judged"

campaign sequence-unjudged discover-sequences-catch
campaign_run "$result"
change app/users.sh 's/^create)/create) exit 1/'
replay "$judged"

campaign sequence-template-fails discover-sequences-catch
change app/users.sh 's/renamed":true/renamed":false/'
campaign_run "sequence [A-Z0-9-]*: not run|didn't pass on its own|$result"

campaign sequence-forged discover-sequences-catch
campaign_run "$result"
cp "$tmp/found.json" "$tmp/whole.json"
forge() {
	label=sequence-forged-$1
	sed "$2" "$tmp/whole.json" >"$tmp/found.json"
	replay "case [^:]*: [a-z_]+|has no sequence entry|is made from|isn't one of sequence entry|$result"
}
forge entry 's/"sequence": *"user-lifecycle"/"sequence": "other"/'
forge operation 's/"operation": *"[a-z]*"/"operation": "erase"/g'

campaign many-discarded discover-list-nan-rows
change discovery.yaml 's/^\(  - table: .*\)/\1\
    max_discard: 0.05/'
campaign_run "more than max_discard 0.05 allows|$result"

campaign keys-vary discover-list-compared
change specs/lists.yaml 's/count: { \$.stdout_json.items: { where: { name: "${row.name}" }, is: 1 } }/keys: { $.stdout_json.map: ["${row.name}"] }/'
change app/print.sh "s/printf ']}\\\\n'/printf '], \"map\": {\"%s\": 1}}\\\\n' \"\$1\"/"
campaign_run "$result"
for table in COUNT UNREAD; do
	echo "$table warned: $(sed -n "/^  $table-T01/,/^  [A-Z]*-T01/{/^  $table/p;/nothing the table/p;}" "$tmp/said" | grep -c "ever varied")"
done
