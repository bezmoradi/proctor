#!/bin/sh
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/review/campaigns.sh

stores() {
	cat >"$at/app/store.sh" <<S
#!/bin/sh
d=\${TMPDIR:?}/discover-left-state-\$1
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

campaign invariant-unjudged discover-left-state
stores
campaign_run "$result"
change app/store.sh 's/echo pong/echo down/'
replay_judged

campaign invariant-gone discover-left-state
campaign_run "$result"
change proctor.yaml 's/id: clean/id: tidy/'
replay_judged

campaign log-gone discover-app-log
budget 10 8
campaign_run "$result"
change proctor.yaml '/^app_logs/d'
printf '#!/bin/sh\nprintf "environment: review\\n" >"$PROCTOR_INSTANCE_DIR/binding.yaml"\n' >"$tmp/changed"
cat "$tmp/changed" >"$at/env/up.sh"
replay_judged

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
replay_judged
