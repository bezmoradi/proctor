#!/bin/sh
f=.discover-shrink-bank
[ -f "$f" ] || printf 'A 100\nB 100\nC 100\n' >"$f"
balance() {
	grep "^$1 " "$f" | cut -d ' ' -f 2
}
case "$1" in
transfer)
	from=$(balance "$2")
	to=$(balance "$3")
	grep -v "^$2 " "$f" >"$f.t"
	echo "$2 $((from - $4))" >>"$f.t"
	grep -v "^$3 " "$f.t" >"$f"
	echo "$3 $((to + $4))" >>"$f"
	rm -f "$f.t"
	echo '{"ok": true}'
	;;
balance)
	echo "{\"balance\": $(balance "$2")}"
	;;
total)
	echo "{\"total\": $(cut -d ' ' -f 2 "$f" | paste -s -d + - | bc)}"
	;;
reset)
	rm -f "$f"
	echo '{"ok": true}'
	;;
esac
