#!/bin/sh
set -eu
printf 'environment: %s\n' "$PROCTOR_INSTANCE_NAME" >"$PROCTOR_INSTANCE_DIR/binding.yaml"
