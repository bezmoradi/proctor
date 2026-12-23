#!/bin/sh
printf '{"items": ['
sep=
for item in "$@"; do
	printf '%s{"name": "%s"}' "$sep" "$item"
	sep=', '
done
printf '], "names": ['
sep=
for item in "$@"; do
	printf '%s"%s"' "$sep" "$item"
	sep=', '
done
printf ']}\n'
