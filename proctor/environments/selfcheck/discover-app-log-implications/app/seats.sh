#!/bin/sh
set -eu
s=${TMPDIR:-/tmp}/discover-app-log-implications-$1
log() { printf '{"time":"%s","level":"%s","msg":"%s","request":"%s"}\n' "$(date +%Y-%m-%dT%H:%M:%S)" "$1" "$2" "$$" >>"$s/app.log"; }
[ "$3" != 2 ] || log ERROR "seat $3 sold twice"
echo "sold $3"
