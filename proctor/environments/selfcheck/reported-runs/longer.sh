#!/bin/sh
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/reported-runs/lib.sh

suite() {
	repo "$1"
	config
	sed -i.bak "s/, instances: { max: 3 }/$2/" proctor/proctor.yaml && rm proctor/proctor.yaml.bak
	echo specifications: >proctor/manifest.yaml
	for f in a b; do
		echo "  - { id: $f, path: specs/$f.yaml }" >>proctor/manifest.yaml
		printf '%s\n' "scenarios: [{ id: $f-1, name: one, steps: [{ id: s, wait: 10100ms, do: cli.run, with: { command: look, args: [ok] }, expect: { equal: { \$.exit_code: 0, \$.stdout_text: \"ok\\n\" } } }] }]" >"proctor/specs/$f.yaml"
	done
	commit base
	mkdir "$tmp/t-$1"
	shift 2
	TMPDIR=$tmp/t-$name proctor run --no-progress "$@" >"$tmp/$name.out" 2>"$tmp/$name.err" &
}

for name in unset one explicit brief; do
	case $name in
	unset) suite unset '' --json ;;
	one) suite one ', instances: { max: 1 }' ;;
	explicit) suite explicit '' --instances 1 ;;
	brief) suite brief '' --brief ;;
	esac
done
wait
for name in unset one explicit brief; do
	echo "$name:$(sed -E 's/took [0-9.]+s on/took TIME on/; s/^/ /' "$tmp/$name.err")"
done
python3 -c 'import json, sys; print("report:", json.load(open(sys.argv[1]))["result"])' "$tmp/unset.out"
