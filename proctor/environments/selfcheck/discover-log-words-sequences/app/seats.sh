#!/bin/sh
set -eu
s=${TMPDIR:-/tmp}/discover-log-words-sequences-$1
log() { printf '{"time":"%s","level":"%s","msg":"%s","request":"%s"}\n' "$(date +%Y-%m-%dT%H:%M:%S)" "$1" "$2" "$$" >>"$s/app.log"; }
trace=$(LC_ALL=C tr -dc a-z </dev/urandom | head -c 10)
case $2 in
sell)
	[ ! -e "$s/sold" ] || log ERROR "seat sold twice, trace $trace"
	: >"$s/sold"
	echo sold
	;;
show) echo "one seat" ;;
reset) rm -f "$s/sold" ;;
esac
