#!/bin/sh
set -eu
cp "$PROCTOR_SHARED_DIR/stamp" "$PROCTOR_INSTANCE_DIR/stamp"
printf 'environment: %s\n' "$PROCTOR_INSTANCE_NAME" >"$PROCTOR_INSTANCE_DIR/binding.yaml"
