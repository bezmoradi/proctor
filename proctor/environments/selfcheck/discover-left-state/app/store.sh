#!/bin/sh
set -eu
d="${TMPDIR:?}/discover-left-state-$1"
case "$2" in
add) if [ "${3#--n=}" -gt 50 ]; then : >"$d/leaked"; fi && echo ok ;;
state) if [ -e "$d/leaked" ]; then echo leaked; else echo clean; fi ;;
*) echo "unknown action $2" >&2 && exit 2 ;;
esac
