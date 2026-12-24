#!/bin/sh
set -eu
rm -rf "${TMPDIR:?}/discover-checkpoint-failures-$PROCTOR_INSTANCE_NAME"
mkdir -p "${TMPDIR:?}/discover-checkpoint-failures-$PROCTOR_INSTANCE_NAME"
printf 'environment: %s\n' "$PROCTOR_INSTANCE_NAME" >"$PROCTOR_INSTANCE_DIR/binding.yaml"
