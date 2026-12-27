#!/bin/sh
tmp=$(mktemp -d) || exit 9
folder=$PWD/proctor/environments/selfcheck/reported-runs
. proctor/environments/selfcheck/reported-runs/lib.sh
export GOMAXPROCS=4

suite() {
	place=$1 how=$2
	shift 2
	rm -rf "$tmp/met"
	mkdir "$tmp/met"
	repo "$place-$how"
	{
		printf 'project: beside\nmanifest: manifest.yaml\ndrivers:\n'
		for d in "$@"; do
			mkdir -p "proctor/drivers/$d"
			cp "$folder/beside.py" "proctor/drivers/$d/driver.py"
			echo "  $d: { command: [python3, driver.py, $tmp/met, \"$(echo "$@" | tr ' ' ,)\", $place, $how], operations: { read: observe }, policy: {} }"
		done
		echo 'environment: { up: env/up.sh, down: env/down.sh, instances: { max: 2 } }'
	} >proctor/proctor.yaml
	printf 'specifications:\n  - { id: a, path: specs/a.yaml, split: scenarios }\n' >proctor/manifest.yaml
	{
		echo scenarios:
		for d in "$@"; do
			for i in 1 2; do
				echo "  - { id: $d-$i, name: $d answers, steps: [{ id: read, do: $d.read, expect: { equal: { \$.said: right } } }] }"
			done
		done
	} >proctor/specs/a.yaml
}

met() {
	if [ -e "$tmp/met/alone" ]; then sort -u "$tmp/met/alone"; else echo "  they met each time"; fi
}

suite drivers answers first second third
commit base
say 'three drivers of one instance' '^RESULT: [A-Z]+' proctor run --brief --instances 1
met

suite drivers fails first second
commit base
lines=3 say 'two that fail, the first one later' 'driver [a-z]+: hello failed|^RESULT: [A-Z]+' proctor run --instances 1

suite drivers hangs first second
commit base
proctor run --instances 1 >"$tmp/stopped" 2>&1 &
run=$!
for d in first second; do until_there "$tmp/met/pid-$d"; done
sleep 0.2
kill -TERM "$run"
wait "$run"
echo "stopped while two drivers start: exit $?"
for d in first second; do
	kill -0 "$(cat "$tmp/met/pid-$d")" 2>/dev/null && echo "  $d still runs"
done

suite instances answers only
authoritative_binding
cat >>proctor/env/up.sh <<'S'
printf 'environment: review\nprograms: { app: { path: "%s", built_sha256: %s } }\ndrivers: { only: { instance: "%s" } }\n' "$APP" "$SUM" "$PROCTOR_INSTANCE" >"$PROCTOR_INSTANCE_DIR/binding.yaml"
S
commit base
say 'two instances of an authoritative run' '^RESULT: [A-Z]+|INVALID.*|INTEGRITY.*|ERROR.*' proctor run --authoritative --rehearse --base HEAD --instances 2 --environment-var "APP=$tmp/app" --environment-var "SUM=$sum" --report "$tmp/report.json"
met
