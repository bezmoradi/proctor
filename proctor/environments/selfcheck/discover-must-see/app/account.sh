#!/bin/sh
set -eu
f="${TMPDIR:?}/discover-must-see-$1-$3"
if [ "$2" = open ]; then
	set -- "${TMPDIR:?}/discover-must-see-$1"-*
	[ -e "$1" ] || shift
	echo "{\"open\": $#}"
	exit 0
fi
[ -e "$f" ] || echo 10 >"$f"
held=$(cat "$f")
case "$2" in
deposit)
	echo $((held + $4)) >"$f"
	echo '{"outcome": "done"}'
	;;
withdraw)
	if [ "$4" -gt "$held" ]; then
		echo '{"outcome": "refused"}'
	else
		echo $((held - $4)) >"$f"
		echo '{"outcome": "done"}'
	fi
	;;
total) echo "{\"held\": $held}" ;;
close) rm -f "$f" ;;
esac
