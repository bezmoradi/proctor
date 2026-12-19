#!/bin/sh
n=$(printf %s "$1" | LC_ALL=C tr -d '\200-\277' | wc -c | tr -d ' ')
if [ "$n" -ge 1 ] && [ "$n" -lt 10 ]; then
	echo accepted
	exit 0
fi
echo "refused: a name is 1 to 10 characters" >&2
exit 1
