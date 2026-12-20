#!/bin/sh
case $1 in
*'${'*)
	echo "refused: a reference" >&2
	exit 1
	;;
esac
printf '%s\n' "$1"
