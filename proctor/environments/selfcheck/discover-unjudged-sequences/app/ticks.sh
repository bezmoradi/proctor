#!/bin/sh
set -eu
f="${TMPDIR:?}/discover-ticks-$1"
case $2 in
tick)
	echo tick >>"$f"
	echo "ticked $3"
	;;
read) echo "ticked $3" ;;
reset)
	n=$(grep -c tick "$f" || true)
	: >"$f"
	[ "$n" -le 2 ] || { echo "$n ticks are too many to undo" >&2 && exit 1; }
	;;
*) echo "unknown action $2" >&2 && exit 2 ;;
esac
