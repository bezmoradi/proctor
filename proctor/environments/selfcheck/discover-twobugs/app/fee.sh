#!/bin/sh
if [ "$1" -ge 500 ]; then
	echo "-1"
	exit 0
fi
if [ "$1" -ge 300 ] && [ "$1" -lt 310 ]; then
	echo "fee: overflow" >&2
	exit 1
fi
echo "$(($1 / 10))"
