#!/bin/sh
f=.discover-shrink-steps-kv
touch "$f"
case "$1" in
put)
	echo "$2 $3" >>"$f"
	echo '{"ok": true}'
	;;
del)
	echo "$2 !" >>"$f"
	echo '{"ok": true}'
	;;
get)
	h=$(grep "^$2 " "$f" | cut -d ' ' -f 2)
	n=$(printf '%s\n' "$h" | grep -c .)
	last=$(printf '%s\n' "$h" | tail -n 1)
	v=$last
	if [ "$n" -ge 4 ] && [ "$(printf '%s\n' "$h" | tail -n 2 | head -n 1)" = "!" ] && [ "$(printf '%s\n' "$h" | head -n $((n - 2)) | grep -vc '!')" -ge 2 ]; then
		v=$(printf '%s\n' "$h" | tail -n 3 | head -n 1)
	fi
	if [ -z "$last" ] || [ "$last" = "!" ] || [ "$v" = "!" ]; then
		echo '{"value": null}'
	else
		echo "{\"value\": $v}"
	fi
	;;
reset)
	rm -f "$f"
	echo '{"ok": true}'
	;;
esac
