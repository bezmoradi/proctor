#!/bin/sh
items=$(printf %s "$1" | tr -d '[] ' | tr ',' '\n' | grep -v '^$' || true)
n=$(printf '%s\n' "$items" | grep -c . || true)
for x in $items; do
	if [ "$x" -ne 0 ] && printf '%s\n' "$items" | grep -qx -- "$((-x))"; then
		echo "pairs: cancelled out" >&2
		exit 70
	fi
done
echo "{\"count\": $n}"
