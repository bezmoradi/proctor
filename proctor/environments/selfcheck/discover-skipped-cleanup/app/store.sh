#!/bin/sh
set -eu
d="${TMPDIR:?}/discover-skipped-cleanup-$1"
case "$2" in
put) echo "$3" >>"$d/items" && echo ok ;;
look) if [ "$(wc -l <"$d/items")" -gt 1 ] || [ "${3#item-}" -gt 50 ]; then echo wrong; else echo right; fi ;;
count) if [ -e "$d/items" ]; then echo 1; else echo 0; fi ;;
wipe) rm -f "$d/items" && echo wiped ;;
*) echo "unknown action $2" >&2 && exit 2 ;;
esac
