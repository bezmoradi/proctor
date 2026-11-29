#!/bin/sh
set -eu
[ -d "$PROCTOR_INSTANCE_DIR" ] && [ -z "$(ls -A "$PROCTOR_INSTANCE_DIR")" ] || { echo "PROCTOR_INSTANCE_DIR isn't an empty folder" >&2; exit 9; }
printf 'environment: %s\n' "$PROCTOR_INSTANCE_NAME" >"$PROCTOR_INSTANCE_DIR/binding.yaml"
sleep 600 >/dev/null 2>&1 &
