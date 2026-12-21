#!/bin/sh
d=$(mktemp -d) || exit 9
cd "$d" || exit 9
git init -q || exit 9
proctor "$@"
code=$?
rm -rf "$d"
exit "$code"
