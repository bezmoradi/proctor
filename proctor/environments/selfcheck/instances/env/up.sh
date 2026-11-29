#!/bin/sh
set -eu
d=${TMPDIR:-/tmp}
find "$PROCTOR_INSTANCE_DIR" -mindepth 1 -delete
printf '%s\n' "$PROCTOR_INSTANCE_NAME" >"$d/proctor-selfcheck-$PROCTOR_INSTANCE_NAME"
printf 'environment: %s\n' "$PROCTOR_INSTANCE_NAME" >"$PROCTOR_INSTANCE_DIR/binding.yaml"
if [ "$PROCTOR_INSTANCE" = 2 ]; then sleep 600 >/dev/null 2>&1 & fi
