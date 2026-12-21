#!/bin/sh
d=$(mktemp -d) || exit 9
mkdir "$d/real" "$d/repo" && ln -s "$d/real" "$d/link" || exit 9
cd "$d/repo" || exit 9
git init -q || exit 9
proctor init --base-url http://127.0.0.1:1 >/dev/null || exit 9
TMPDIR="$d/link" proctor env up >"$d/out" 2>&1
code=$?
TMPDIR="$d/link" proctor env down >>"$d/out" 2>&1 || code=8
sed "s#$d#@TMP@#g" "$d/out"
rm -rf "$d"
exit "$code"
