#!/bin/sh
if grep -q '^bad:' "$1"; then
	echo "refused: the settings file has a bad key" >&2
	exit 1
fi
echo read
