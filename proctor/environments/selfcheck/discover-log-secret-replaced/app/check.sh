#!/bin/sh
set -eu
s=${TMPDIR:-/tmp}/discover-log-secret-replaced-$1
n=$(($(cat "$s/checks" 2>/dev/null || echo 0) + 1))
echo "$n" >"$s/checks"
[ "$n" != 8 ] || echo '{"level":"INFO","msg":"rotated with second-second-second"}' >"$s/app.log"
echo checked
