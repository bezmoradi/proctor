#!/bin/sh
if printf %s "$1" | LC_ALL=C grep -q "$(printf '[\200-\377] ')"; then
	echo "slug: crashed" >&2
	exit 70
fi
printf '%s\n' "$1" | tr ' ' '-'
