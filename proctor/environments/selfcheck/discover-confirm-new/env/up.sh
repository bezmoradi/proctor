#!/bin/sh
set -eu
rm -rf "${TMPDIR:?}/discover-confirm-new-$PROCTOR_INSTANCE_NAME"
mkdir -p "${TMPDIR:?}/discover-confirm-new-$PROCTOR_INSTANCE_NAME"
printf 'environment: %s\n' "$PROCTOR_INSTANCE_NAME" >"$PROCTOR_INSTANCE_DIR/binding.yaml"
