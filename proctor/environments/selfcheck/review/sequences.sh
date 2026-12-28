#!/bin/sh
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/review/campaigns.sh

campaign model-read discover-model
budget 13 8
change specs/kv.yaml '/id: get/,/expect:/s/equal: { \$.exit_code: 0, \$.stdout_json.value: [^}]* }/equal: { $.exit_code: 0 }, at_least: { $.stdout_json.value: 1 }/'
campaign_run "$result"
replay_judged

campaign sequence-unjudged discover-sequences-catch
budget 4 8
campaign_run "$result"
change app/users.sh 's/^create)/create) exit 1/'
replay_judged

campaign sequence-template-fails discover-sequences-catch
budget 4 8
change app/users.sh 's/renamed":true/renamed":false/'
campaign_run "sequence [A-Z0-9-]*: not run|didn't pass on its own|$result"

campaign sequence-forged discover-sequences-catch
budget 4 8
campaign_run "$result"
cp "$tmp/found.json" "$tmp/whole.json"
forge() {
	label=sequence-forged-$1
	sed "$2" "$tmp/whole.json" >"$tmp/found.json"
	replay "case [^:]*: [a-z_]+|has no sequence entry|is made from|isn't one of sequence entry|$result"
}
forge entry 's/"sequence": *"user-lifecycle"/"sequence": "other"/'
forge operation 's/"operation": *"[a-z]*"/"operation": "erase"/g'
