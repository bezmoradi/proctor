#!/bin/sh
set -eu
f="${TMPDIR:?}/discover-leave-out-$1-$3"
[ -e "$f" ] || echo "0 true" >"$f"
read -r held whole <"$f"
case "$2" in
push)
	held=$((held + 1))
	[ "$held" -le 6 ] || whole=false
	;;
pop) [ "$held" -eq 0 ] || held=$((held - 1)) ;;
clear) held=0 ;;
look)
	printf '{"held": %s, "whole": %s}\n' "$held" "$whole"
	exit 0
	;;
reset)
	rm -f "$f"
	exit 0
	;;
esac
echo "$held $whole" >"$f"
