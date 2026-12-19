#!/bin/sh
if [ "$1" -ge 1000 ]; then
	echo "-$1"
	exit 0
fi
echo "$(($1 / 100))"
