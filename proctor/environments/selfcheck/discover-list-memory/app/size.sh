#!/bin/sh
n=$(wc -c | tr -d ' ')
if [ "$n" -gt 1000 ]; then
	echo "refused: $n bytes" >&2
	exit 1
fi
echo accepted
