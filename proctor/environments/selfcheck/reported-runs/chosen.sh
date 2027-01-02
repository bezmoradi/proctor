#!/bin/sh
tmp=$(mktemp -d) || exit 9
script=$PWD/proctor/environments/selfcheck/reported-runs/chosen.py
. proctor/environments/selfcheck/reported-runs/lib.sh

suite() {
	repo "$1"
	config
	shift
	echo specifications: >proctor/manifest.yaml
	for f in "$@"; do
		echo "  - { id: $f, path: specs/$f.yaml }" >>proctor/manifest.yaml
		echo scenarios: >"proctor/specs/$f.yaml"
		printf '%s\n' "  - { id: $f-1, name: one, steps: [{ id: s, do: cli.run, with: { command: look, args: [ok] }, expect: { equal: { \$.exit_code: 0, \$.stdout_text: \"ok\\n\" } } }] }" >>"proctor/specs/$f.yaml"
	done
	printf '%s\n' "  - { id: $f-2, name: two, steps: [{ id: s, do: cli.run, with: { command: look, args: [ok] }, expect: { equal: { \$.exit_code: 0, \$.stdout_text: \"ok\\n\" } } }] }" >>"proctor/specs/$f.yaml"
	authoritative_binding
	commit base
}

chosen() { python3 -I "$script" "$@"; }

suite many a b c d
chosen 1 'since Proctor may use 1 core and chooses at most one instance for every 2' 1 --json
chosen 1 'since Proctor may use 2 cores and chooses at most one instance for every 2' 2 --json
chosen 2 'since Proctor may use 5 cores and chooses at most one instance for every 2' 5 --json
chosen 3 'the most proctor/proctor.yaml allows (environment.instances.max)' 8 --json
chosen 2 'since the selection holds 2 files to share out, and a file runs whole on one instance' 8 --json --only a,b
chosen 3 "the most the base commit's proctor.yaml allows (environment.instances.max)" 8 --json --authoritative --rehearse --base HEAD --report "$tmp/report.json"
echo 'nothing is said:'
chosen 1 '' 8 --json --only a
chosen 2 '' 8 --json --instances 2
chosen 3 '' 8 --brief --report "$tmp/brief.json"
echo 'the log says why:'
logged() {
	echo "$*: $(HOME=$tmp GOMAXPROCS=8 proctor run --no-progress --log always "$@" 2>/dev/null >"$tmp/logged" && cat "$tmp"/.proctor/logs/*.jsonl | sed -n 's/.*"msg":"instances chosen".*"why":"\([^"]*\)".*/\1/p')"
	rm -r "$tmp/.proctor"
}
logged --only a
logged --instances 2
proctor env up >/dev/null 2>&1 || exit 9
proctor env up >/dev/null 2>&1 || exit 9
echo 'two of three numbers are kept up:'
chosen 1 'since no more of the instance numbers 1 to 3 are free' 8 --json
chosen 1 '' 8 --json --reuse-instance 1
logged --reuse-instance 1
proctor env up >/dev/null 2>&1 || exit 9
say 'all are kept up' 'this run needs 1 free instance number, and none of 1 to 3 is free' env GOMAXPROCS=8 proctor run --no-progress
for i in 1 2 3; do proctor env down --instance "$i" >/dev/null 2>&1; done
sed -i.bak 's/, instances: { max: 3 }//' proctor/proctor.yaml && rm proctor/proctor.yaml.bak
echo 'without a maximum:'
chosen 1 '' 8 --json
logged --brief
