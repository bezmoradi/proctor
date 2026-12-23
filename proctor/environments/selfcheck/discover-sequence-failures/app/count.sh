#!/bin/sh
set -eu
f="${TMPDIR:?}/discover-sequence-failures-$1/$3"
case "$2" in
start) : >"$f" ;;
bump) echo x >>"$f" ;;
read)
	n=$(($(wc -l <"$f")))
	a=ok b=ok
	[ "$n" -lt 2 ] || a=bad
	[ "$n" -lt 4 ] || b=bad
	printf '{"a":"%s","b":"%s"}\n' "$a" "$b"
	;;
peek)
	n=$(($(wc -l <"$f")))
	a=ok b=ok
	[ "$n" -lt 2 ] || [ "$n" -gt 3 ] || a=bad
	[ "$n" -lt 2 ] || b=bad
	printf '{"a":"%s","b":"%s"}\n' "$a" "$b"
	;;
drop) rm -f "$f" ;;
*) echo "unknown action $2" >&2 && exit 2 ;;
esac
