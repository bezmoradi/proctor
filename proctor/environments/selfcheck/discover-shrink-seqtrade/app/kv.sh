#!/bin/sh
f=.discover-shrink-seqtrade-kv
touch "$f"
case "$1" in
put)
	echo "$2 $3" >>"$f"
	echo '{"ok": true}'
	;;
del)
	grep -v "^$2 " "$f" >"$f.t" || true
	mv "$f.t" "$f"
	echo '{"ok": true}'
	;;
get)
	h=$(grep "^$2 " "$f" | cut -d ' ' -f 2)
	if [ -z "$h" ]; then
		echo '{"value": null}'
		exit 0
	fi
	n=$(printf '%s\n' "$h" | grep -c .)
	sum=$(printf '%s\n' "$h" | paste -s -d + - | bc)
	if [ "$n" -ge 2 ] && [ "$sum" -ge 3 ]; then
		printf '{"value": %s}\n' "$(printf '%s\n' "$h" | head -n 1)"
	else
		printf '{"value": %s}\n' "$(printf '%s\n' "$h" | tail -n 1)"
	fi
	;;
reset)
	rm -f "$f"
	echo '{"ok": true}'
	;;
esac
