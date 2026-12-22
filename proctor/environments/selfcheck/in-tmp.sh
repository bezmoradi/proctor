#!/bin/sh
d=$(mktemp -d) || exit 9
n=$#
i=0
while [ "$i" -lt "$n" ]; do
	a=$1
	shift
	case $a in
	@TMP@*) a=$d${a#@TMP@} ;;
	esac
	set -- "$@" "$a"
	i=$((i + 1))
done
"$@"
code=$?
rm -rf "$d"
exit "$code"
