#!/bin/sh
set -eu
f="${TMPDIR:?}/discover-confirm-new-$1/ten"
a=ok b=ok
[ "$2" -lt 10 ] || b=bad
if [ "$2" -eq 10 ]; then
	[ ! -e "$f" ] || a=bad
	: >"$f"
fi
printf '{"a":"%s","b":"%s"}\n' "$a" "$b"
