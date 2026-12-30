#!/bin/sh
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/review/lib.sh

repo leftover
cat >proctor/proctor.yaml <<Y
project: reported-leftover
manifest: manifest.yaml
environment: { up: env/up.sh, down: env/down.sh }
drivers:
  app:
    official: cli
    policy:
      commands:
        beat: { program: sh, args: [-c, 'echo \$\$ >"$tmp/beating"; until [ -e "$tmp/stop" ]; do echo beat >>"$tmp/beats"; sleep 0.1; done'], kind: observe }
Y
cat >proctor/specs/a.yaml <<'Y'
scenarios:
  - id: BEAT
    name: a command that never ends
    steps:
      - { id: beat, do: app.run, with: { command: beat }, timeout: 60s, expect: { equal: { $.exit_code: 0, $.stdout_text: "x" } } }
Y

beats() {
	if [ -f "$tmp/beats" ]; then wc -l <"$tmp/beats"; else echo 0; fi
}

proctor run --no-progress >"$tmp/said" 2>&1 &
run=$!
tries=0
until [ "$(beats)" -gt 2 ]; do
	tries=$((tries + 1))
	[ "$tries" -le 300 ] || { echo "the command never started"; exit 9; }
	sleep 0.1
done
kill -TERM "$run"
wait "$run"
echo "interrupted: exit $?"
tries=0
while kill -0 "$(cat "$tmp/beating")" 2>/dev/null && [ "$tries" -lt 30 ]; do
	tries=$((tries + 1))
	sleep 0.1
done
if [ "$tries" -lt 30 ]; then
	echo "the command ended with the run"
else
	echo "the command still runs"
	touch "$tmp/stop"
	sleep 1
fi
