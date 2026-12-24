#!/bin/sh
d="${TMPDIR:?}/discover-fault-failures-$1"
s=ok
curl -s "$SIM_URL/v1/greeting" >/dev/null || s=bad
case "$2" in
greet) ;;
leak) [ "$s" = ok ] || : >"$d/part" ;;
state) if [ -e "$d/part" ]; then echo leaked; else echo clean; fi && exit 0 ;;
*) echo "unknown action $2" >&2 && exit 2 ;;
esac
printf '{"a":"%s","b":"%s"}\n' "$s" "$s"
