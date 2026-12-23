#!/bin/sh
set -eu
s=${TMPDIR:-/tmp}/discover-log-unread-$1
log() { printf '{"time":"%s","level":"%s","msg":"%s"}\n' "$(date +%Y-%m-%dT%H:%M:%S)" "$1" "$2" >>"$s/app.log"; }
if [ "$3" = 23 ]; then
	echo "seat map is nil" >>"$s/app.log"
elif [ "$3" = 140 ]; then
	if [ ! -e "$s/tried" ]; then
		: >"$s/tried"
		echo "not sold"
		exit 0
	fi
	echo "seat map is stale" >>"$s/app.log"
elif [ "$3" -gt 40 ] && [ "$3" -le 80 ] && [ ! -e "$s/once" ]; then
	: >"$s/once"
	echo "goroutine 7 [running]" >>"$s/app.log"
fi
log INFO "seat $3 sold"
echo "sold $3"
