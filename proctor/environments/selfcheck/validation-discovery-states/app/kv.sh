#!/bin/sh
f=.discover-model-kv
touch "$f"
case "$1" in
put)
	if grep -q '^!dirty$' "$f"; then
		grep -v '^!dirty$' "$f" >"$f.t" || true
	else
		grep -v "^$2=" "$f" >"$f.t" || true
		echo "$2=$3" >>"$f.t"
	fi
	mv "$f.t" "$f"
	echo '{"ok": true}'
	;;
del)
	grep -q "^$2=" "$f" || echo '!dirty' >>"$f"
	grep -v "^$2=" "$f" >"$f.t" || true
	mv "$f.t" "$f"
	echo '{"ok": true}'
	;;
get)
	v=$(grep "^$2=" "$f" | cut -d= -f2-)
	if [ -n "$v" ]; then
		echo "{\"value\": $v}"
	else
		echo '{"value": null}'
	fi
	;;
reset)
	rm -f "$f"
	echo '{"ok": true}'
	;;
esac
