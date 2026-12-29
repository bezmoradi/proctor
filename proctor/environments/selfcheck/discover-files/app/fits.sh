#!/bin/sh
if [ "${#2}" -ge 1 ] && [ "${#2}" -le "$1" ]; then
	echo accepted
	exit 0
fi
echo "refused: at most $1 characters" >&2
exit 1
