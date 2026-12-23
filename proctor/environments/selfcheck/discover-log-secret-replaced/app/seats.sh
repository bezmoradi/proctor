#!/bin/sh
set -eu
s=${TMPDIR:-/tmp}/discover-log-secret-replaced-$1
log() { printf '{"time":"%s","level":"%s","msg":"%s","request":"%s"}\n' "$(date +%Y-%m-%dT%H:%M:%S)" "$1" "$2" "$$" >>"$s/app.log"; }
case $3 in
99) log ERROR "seat $3 sold twice, request $$-$(date +%s)" ;;
*) log INFO "seat $3 sold" ;;
esac
echo "sold $3"
