#!/bin/sh
set -eu
s=${TMPDIR:-/tmp}/discover-app-log-sequences-$1
log() { printf '{"time":"%s","level":"%s","msg":"%s","request":"%s"}\n' "$(date +%Y-%m-%dT%H:%M:%S)" "$1" "$2" "$$" >>"$s/app.log"; }
case $2 in
sell)
	[ ! -e "$s/sold" ] || log ERROR "seat sold twice, request $$"
	: >"$s/sold"
	echo sold
	;;
show) echo "one seat" ;;
reset) rm -f "$s/sold" ;;
esac
