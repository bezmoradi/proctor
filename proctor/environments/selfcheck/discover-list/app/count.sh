#!/bin/sh
items=$(printf %s "$1" | tr -d '[] ' | tr ',' '\n' | grep -v '^$' || true)
n=$(printf '%s\n' "$items" | grep -c . || true)
d=$(printf '%s\n' "$items" | grep . | sort | uniq -d | grep -c . || true)
if [ "$n" -gt 3 ] && [ "$d" -gt 0 ]; then
	echo "count: crashed" >&2
	exit 70
fi
echo "{\"count\": $n}"
