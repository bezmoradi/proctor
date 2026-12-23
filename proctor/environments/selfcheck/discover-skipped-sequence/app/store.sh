#!/bin/sh
set -eu
f="${TMPDIR:?}/discover-skipped-sequence-$1/items"
case "$2" in
put) echo "$3" >>"$f" && echo ok ;;
look) if [ "$(grep -c "^$3\$" "$f")" -gt 1 ]; then echo wrong; else echo right; fi ;;
wipe) rm -f "$f" && echo wiped ;;
*) echo "unknown action $2" >&2 && exit 2 ;;
esac
