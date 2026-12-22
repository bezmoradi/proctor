#!/bin/sh
d=$(mktemp -d) || exit 9
mkdir "$d/real" && ln -s "$d/real" "$d/link" || exit 9
proctor diff -r "$d/link" --base HEAD 2>"$d/err"
code=$?
sed "s#$d#@TMP@#g" "$d/err" >&2
rm -rf "$d"
exit "$code"
