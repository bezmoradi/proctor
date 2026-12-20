#!/bin/sh
if [ "$1" -ge 1000 ]; then
	echo "limit: over" >&2
	exit 70
fi
echo accepted
