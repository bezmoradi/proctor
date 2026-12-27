#!/bin/sh
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/review/campaigns.sh

campaign difference-unjudged discover-differential-found
budget 8 8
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
replay_judged

campaign path-not-compared discover-differential-found
budget 8 8
campaign_run "$result"
change discovery.yaml 's/compare: .*/compare: [$.exit_code]/'
replay_judged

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
