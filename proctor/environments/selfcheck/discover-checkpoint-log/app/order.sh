#!/bin/sh
set -eu
s=${TMPDIR:-/tmp}/discover-checkpoint-log-$1
case $2 in
open) echo open >"$s/order" ;;
pay) echo paid >"$s/order" ;;
close)
	[ "$(cat "$s/order")" = paid ] || echo "closed an unpaid order" >>"$s/app.log"
	rm -f "$s/order"
	;;
state) if [ -e "$s/order" ]; then cat "$s/order"; else echo "no order"; fi; exit 0 ;;
esac
echo "$2"
