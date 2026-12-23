#!/bin/sh
set -eu
s=${TMPDIR:-/tmp}/discover-log-apart-$1
log() { printf '{"time":"%s","level":"%s","msg":"%s","request":"%s"}\n' "$(date +%Y-%m-%dT%H:%M:%S)" "$1" "$2" "$$" >>"$s/app.log"; }
trace=$(LC_ALL=C tr -dc a-z </dev/urandom | head -c 10)
case $3 in
2[0-9]) log ERROR "payment failed $trace" ;;
35) log ERROR "payment failed to be recorded and the ledger lost the refund of another customer" ;;
*) log INFO "seat $3 sold" ;;
esac
echo "sold $3"
