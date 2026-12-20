#!/bin/sh
p=$(command -v proctor) || exit 9
d=$(mktemp -d) || exit 9
cp -p "$p" "$(dirname "$p")/proctor-driver-cli" "$d/" || exit 9
: >"$d/selfcheck-tamper-cli-driver"
PATH="$d:$PATH" proctor discover -c "$1" --no-progress --json
s=$?
rm -rf "$d"
exit $s
