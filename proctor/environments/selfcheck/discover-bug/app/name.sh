#!/bin/sh
if [ "${#1}" -ge 1 ] && [ "${#1}" -lt 20 ]; then
	echo accepted
	exit 0
fi
echo "refused: a name is 1 to 20 characters" >&2
exit 1
