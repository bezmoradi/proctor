#!/bin/sh
echo run >>"$1"
if [ "$(wc -l <"$1")" -gt 25 ]; then
	kill -INT "$(cat "$1.pid")"
	exec sleep 30
fi
[ "$2" -lt 10000 ] || exit 1
echo created
