#!/bin/sh
a=ok b=ok
if [ "$IMPL" = fast ]; then
	case "$1" in
	own)
		[ "$2" -lt 10 ] || a=bad
		[ "$2" -lt 300 ] || b=bad
		;;
	keep)
		[ "$2" -lt 10 ] || [ "$2" -gt 199 ] || a=bad
		[ "$2" -lt 10 ] || b=bad
		;;
	esac
fi
printf '{"a":"%s","b":"%s"}\n' "$a" "$b"
