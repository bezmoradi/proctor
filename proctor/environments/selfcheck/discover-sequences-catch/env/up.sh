#!/bin/sh
set -eu
d="${TMPDIR:?}/discover-users-$PROCTOR_INSTANCE_NAME"
rm -rf "$d"
mkdir -p "$d"
echo 0 >"$d/next"
printf 'environment: %s\n' "$PROCTOR_INSTANCE_NAME" >"$PROCTOR_INSTANCE_DIR/binding.yaml"
