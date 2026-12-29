#!/bin/sh
here=$(pwd)
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/review/lib.sh
installed=$(dirname "$(command -v proctor)")
suite() {
	repo "$1"
	mkdir -p proctor/drivers/a_count
	cp "$here/proctor/environments/selfcheck/checking/counted.py" proctor/drivers/a_count/driver.py
	cat >proctor/proctor.yaml <<Y
project: copies
manifest: manifest.yaml
environment: { up: env/up.sh, down: env/down.sh }
drivers:
  a_count: { command: [python3, driver.py, "$tmp/programs"], operations: { read: observe }, policy: {} }
  cli: { official: cli, policy: { commands: { see: { program: echo, args: [seen], kind: observe, targets: [see] } } } }
Y
	python3 - "$2" >proctor/specs/a.yaml <<'P'
import sys

print("scenarios:")
print("  - { id: count, name: counts the drivers, steps: [{ id: count, do: a_count.read, expect: { equal: { $.counted: true } } }] }")
for start in range(0, int(sys.argv[1]), 100):
    print(f"  - id: s{start}\n    name: sees {start}\n    steps:")
    for i in range(start, start + 100):
        command = "missing" if i % 700 == 650 else "see"
        print(f"      - {{ id: s{i}, do: cli.run, with: {{ command: {command} }}, expect: {{ equal: {{ $.exit_code: 0, $.stdout_text: \"seen\\n\" }} }} }}")
P
	commit base
}
check() {
	rm -rf "$tmp/programs"
	mkdir "$tmp/programs"
	cp -p "$installed/proctor" "$installed/proctor-driver-cli" "$tmp/programs/" || exit 9
	GOMAXPROCS=$2 "$tmp/programs/proctor" validate >"$tmp/said" 2>&1
	code=$?
	drivers=$(sort -u "$tmp/programs/started" | wc -l)
	left=$(xargs -n 1 ps -o command= -p <"$tmp/programs/started" | grep -c "$tmp/programs/")
	echo "$1 on $2: exit $code, $((drivers)) drivers, $left left, $(grep -cE 'steps\[[0-9]+\]' "$tmp/said") steps refused"
	sed -E 's/started in [0-9]+ms/started/' "$tmp/said" >"$tmp/$1-$2"
}
suite small 900
check small 8
suite middle 1500
check middle 8
suite large 2500
for cores in 1 2 8; do check large "$cores"; done
cmp "$tmp/large-1" "$tmp/large-2" && cmp "$tmp/large-1" "$tmp/large-8" && echo 'the same report each time'
