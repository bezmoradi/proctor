#!/bin/sh
set -eu
s=${TMPDIR:-/tmp}/discover-app-log-together-$1
log() { printf '{"time":"%s","level":"%s","msg":"%s","request":"%s"}\n' "$(date +%Y-%m-%dT%H:%M:%S)" "$1" "$2" "$$" >>"$s/app.log"; }
case $2 in
open) : >"$s/sold" ;;
sell)
	echo "$3" >>"$s/sold"
	[ "$(wc -l <"$s/sold")" -ne 2 ] || log ERROR "seat map stale after $(wc -l <"$s/sold" | tr -d ' ') sales"
	echo "sold $3"
	;;
esac
