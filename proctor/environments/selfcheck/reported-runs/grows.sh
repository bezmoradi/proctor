#!/bin/sh
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/reported-runs/growing.sh

suite grows 2 1 36
kept up 2
begun grows &
chosen grows
kept down 2
suite fails 2 1 36
kept up 2
FAILS=2 begun fails &
chosen fails
kept down 2
suite older 3 1 40
kept up 2
kept up 3
begun older &
until_there "$tmp/t/proctor-instances/older/more.turn-1"
proctor run --no-progress --only S-1,S-2 >"$tmp/newer.txt" 2>&1 &
until grep -q 'waiting: ' "$tmp/newer.txt"; do sleep 0.1; done
kept down 2
kept down 3
wait
for run in grows fails; do
	told "$run"
	counted "$run"
done
echo "newer, which waited: $(grep -oE '^proctor run: [0-9]+ instance|^RESULT: [A-Z]+' "$tmp/newer.txt" | paste -sd ' ' -)"
echo "older: $(grep -cE '^proctor run: instance [23] starts too' "$tmp/older.txt") instances added, $(grep -o '^RESULT: [A-Z]*' "$tmp/older.txt")"
