#!/bin/sh
d=$(mktemp -d) || exit 9
if [ "$1" = text ]; then
	proctor discover -c "$2" --no-progress --replay "$3" --promote "$d/promoted"
else
	proctor discover -c "$2" --no-progress --json --replay "$3" --promote "$d/promoted"
fi
s=$?
(cd "$d" && find . -type f | sort | sed 's/^/written: /') >&2
for f in "$d"/promoted/*; do
	[ -f "$f" ] && cat "$f" >&2
done
rm -rf "$d"
exit $s
