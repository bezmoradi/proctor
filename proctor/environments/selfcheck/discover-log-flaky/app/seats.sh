#!/bin/sh
set -eu
s=${TMPDIR:-/tmp}/discover-log-flaky-$1
log() { printf '{"time":"%s","level":"%s","msg":"%s","request":"%s"}\n' "$(date +%Y-%m-%dT%H:%M:%S)" "$1" "$2" "$$" >>"$s/app.log"; }
n=0
[ "$3" != 23 ] || n=$(($(cat "$s/tries" 2>/dev/null || echo 0) + 1))
[ "$n" = 0 ] || echo "$n" >"$s/tries"
if [ "$n" = 0 ]; then
	log INFO "seat $3 sold"
elif [ "$n" -le 4 ]; then
	log ERROR "seat sold twice"
else
	log ERROR "ledger database corrupted, refunds lost"
	log ERROR "backup of yesterday deleted"
fi
echo "sold $3"
