#!/bin/sh
set -eu
f="${TMPDIR:?}/discover-checkpoint-failures-$1/open"
case "$2" in
begin) : >"$f" ;;
end) rm -f "$f" ;;
state) if [ -e "$f" ]; then echo '{"debit":1,"credit":1}'; else echo '{"debit":0,"credit":0}'; fi ;;
*) echo "unknown action $2" >&2 && exit 2 ;;
esac
