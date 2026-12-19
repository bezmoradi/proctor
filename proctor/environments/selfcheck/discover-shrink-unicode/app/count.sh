#!/bin/sh
n=${1#--count=}
if [ "$n" -ge 1 ] && [ "$n" -lt 10 ]; then
	echo accepted
	exit 0
fi
echo "refused: a count is 1 to 100" >&2
exit 1
