#!/bin/sh
set -eu
s=${TMPDIR:-/tmp}/discover-log-words-$1
log() { printf '{"time":"%s","level":"%s","msg":"%s","request":"%s"}\n' "$(date +%Y-%m-%dT%H:%M:%S)" "$1" "$2" "$$" >>"$s/app.log"; }
trace=$(LC_ALL=C tr -dc a-z </dev/urandom | head -c 10)
case $3 in
2[0-9]) log ERROR "seat $3 sold twice, trace $trace" ;;
35)
	log ERROR "receipt printer offline, trace $trace"
	log ERROR "ledger closed too early, trace $trace"
	;;
*) log INFO "seat $3 sold" ;;
esac
echo "sold $3"
