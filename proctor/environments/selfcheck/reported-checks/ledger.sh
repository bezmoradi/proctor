#!/bin/sh
f=$LEDGER/ledger-$2
case $1 in
sum)
	sleep "$SLOW"
	echo "$2 $3" >>"$LEDGER/ran"
	[ "$2 $3" = "sub 3" ] && echo wrong || echo right
	exit
	;;
wipe) rm -f "$f" ;;
open) printf '{"id":"%s"}\n' "$2" && exit ;;
*) echo "$1" >>"$f" ;;
esac
[ -e "$f" ] && [ "$(tail -n 2 "$f" | tr '\n' ' ')" = "edit edit " ] && echo lost || echo kept
