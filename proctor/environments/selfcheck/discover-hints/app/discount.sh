#!/bin/sh
if [ "$1" -gt 1000 ] && [ "$1" -le 1003 ]; then
	echo '{"discount": -1}'
	exit 0
fi
if [ "$1" -gt 5000 ] && [ "$1" -le 5003 ]; then
	echo "discount: no tier" >&2
	exit 1
fi
if [ "$1" -ge 1000 ]; then
	echo "{\"discount\": $(($1 / 10))}"
else
	echo '{"discount": 0}'
fi
