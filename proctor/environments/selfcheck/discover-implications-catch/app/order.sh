#!/bin/sh
q="${1#--qty=}"
case "$q" in
''|*[!0-9]*) echo '{"status":"refused"}' && exit 1 ;;
esac
printf '{"status":"shipped","qty":%s,"boxes":%s}\n' "$q" "$((q / 10))"
