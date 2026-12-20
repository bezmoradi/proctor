#!/bin/sh
if [ "${#1}" -ge 15 ] && [ ! -e .discover-flaky-seen ]; then
	: >.discover-flaky-seen
	echo "name: timed out" >&2
	exit 75
fi
echo accepted
