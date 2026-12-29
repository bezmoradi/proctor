#!/bin/sh
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/reported-runs/gone.sh

closes 'run in a scenario' hang run --instances 1
closes 'run in up' hang-up run --instances 1

leaves 'the reader of run leaves after one line of progress' 'head -n 1' run --instances 1
leaves 'the reader of a run that passes leaves before its result' true run --instances 1 --no-progress --only A-1

fresh hang
nohup proctor run --instances 1 >"$tmp/said" 2>&1 &
pid=$!
until_there "$at/app"
kill -HUP "$pid"
rm "$at/hang"
kill "$(cat "$at/app")"
wait "$pid"
echo "run under nohup: exit $?"
echo "  scripts: $(xargs <"$at/ran")"
grep '^RESULT' "$tmp/said" | sed 's/^/  /'

fresh hang hold-down
proctor run --instances 1 >"$tmp/said" 2>&1 &
pid=$!
until_there "$at/app"
kill -HUP "$pid"
until_there "$at/down"
kill -HUP "$pid"
kill -INT "$pid"
sleep 0.5
: >"$at/go"
wait "$pid" 2>/dev/null
echo "two signals more during down: exit $?"
left
