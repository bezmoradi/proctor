#!/bin/sh
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/review/lib.sh

repo killed
cat >proctor/proctor.yaml <<Y
project: review-killed
manifest: manifest.yaml
drivers:
  cli:
    official: cli
    policy:
      commands:
        work: { program: sh, args: [-c, 'echo \$\$ >"$tmp/working"; i=0; while [ \$i -lt 60 ]; do i=\$((i + 1)); echo \$i >>"$tmp/work"; sleep 0.1; done; echo done'], kind: observe }
environment: { up: env/up.sh, down: env/down.sh }
Y
cat >proctor/specs/a.yaml <<'Y'
scenarios:
  - { id: K-1, name: one, steps: [{ id: s, do: cli.run, with: { command: work }, timeout: 20s, expect: { equal: { $.exit_code: 0, $.stdout_text: "done\n" } } }] }
Y
lines() { wc -l <"$tmp/work" | tr -d ' '; }
: >"$tmp/work"
proctor run --no-progress >"$tmp/said" 2>&1 &
run=$!
n=0
until [ -s "$tmp/work" ] || [ "$n" -gt 150 ]; do
	n=$((n + 1))
	sleep 0.1
done
if ! kill -9 "$run"; then
	cat "$tmp/said"
	exit 1
fi
at_the_kill=$(lines)
n=0
while kill -0 "$(cat "$tmp/working")" 2>/dev/null && [ "$n" -lt 20 ]; do
	n=$((n + 1))
	sleep 0.1
done
if [ "$at_the_kill" -gt 0 ] && [ "$n" -lt 20 ]; then
	echo "killed: the command stopped with proctor"
else
	echo "killed: the command went on, from $at_the_kill lines to $(lines)"
fi
