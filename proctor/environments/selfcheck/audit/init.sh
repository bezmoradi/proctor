#!/bin/sh
d=$(mktemp -d) || exit 9
cd "$d" || exit 9
git init -q || exit 9
proctor init --base-url http://127.0.0.1:1
code=$?
rm -rf "$d"
exit "$code"
