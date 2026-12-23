#!/bin/sh
set -eu
d="${TMPDIR:?}/discover-ledger-$1"
case "$2" in
begin) : >"$d/pending" && echo begun ;;
commit) rm -f "$d/pending" && echo committed ;;
rollback) rm -f "$d/pending" && echo "rolled back" ;;
state) if [ -e "$d/pending" ]; then echo pending; else echo settled; fi ;;
*) echo "unknown action $2" >&2 && exit 2 ;;
esac
