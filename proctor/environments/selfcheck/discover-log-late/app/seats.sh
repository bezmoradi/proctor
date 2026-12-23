#!/bin/sh
set -eu
s=${TMPDIR:-/tmp}/discover-log-late-$1
log() { printf '{"time":"%s","level":"%s","msg":"%s","request":"%s"}\n' "$(date +%Y-%m-%dT%H:%M:%S)" "$1" "$2" "$$" >>"$s/app.log"; }
n=$(($(cat "$s/errors" 2>/dev/null || echo 0) + 1))
node=beta
[ "$n" -gt 7 ] || node=alpha
if [ $(($3 % 6)) = 0 ]; then
	echo "$n" >"$s/errors"
	log ERROR "node $node failed to sell the seat"
else
	log INFO "seat $3 sold"
fi
echo "sold $3"
