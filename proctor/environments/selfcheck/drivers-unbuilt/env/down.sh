#!/bin/sh
pidfile=$PROCTOR_INSTANCE_DIR/http.pid
[ -f "$pidfile" ] || exit 0
p=$(cat "$pidfile")
kill "$p" 2>/dev/null || true
n=0
while kill -0 "$p" 2>/dev/null; do
	n=$((n + 1))
	[ "$n" -le 100 ] || exit 1
	sleep 0.1
done
