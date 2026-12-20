#!/bin/sh
if [ "${#1}" -ge 15 ]; then
	seen=".discover-flaky-after-$(printf %s "$1" | cksum | cut -d ' ' -f 1)"
	runs=$(cat "$seen" 2>/dev/null || echo 0)
	echo $((runs + 1)) >"$seen"
	if [ "$runs" -lt 2 ]; then
		echo "name: timed out" >&2
		exit 75
	fi
fi
echo accepted
