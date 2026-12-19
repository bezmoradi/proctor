#!/bin/sh
q="${1#--qty=}"
case "$q" in
''|*[!0-9]*) echo '{"status":"refused"}' && exit 1 ;;
esac
if [ "$q" -gt 40 ]; then
	printf '{"status":"held","qty":%s}\n' "$q"
else
	printf '{"status":"shipped","qty":%s}\n' "$q"
fi
