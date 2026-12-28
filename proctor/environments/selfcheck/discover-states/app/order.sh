#!/bin/sh
set -eu
f="${TMPDIR:?}/discover-states-$1-$3"
state=$(cat "$f" 2>/dev/null || echo open)
to() {
	echo "$1" >"$f"
	echo '{"ok": true}'
	exit 0
}
case "$2/$state" in
status/*)
	echo "{\"state\": \"$state\"}"
	exit 0
	;;
reset/*)
	rm -f "${TMPDIR:?}/discover-states-$1"-*
	exit 0
	;;
pay/open) to paid ;;
ship/paid) to shipped ;;
cancel/open | cancel/paid) to cancelled ;;
ship/cancelled) to shipped ;;
cancel/shipped) echo cancelled >"$f" ;;
esac
echo '{"error": "wrong_state"}'
exit 1
