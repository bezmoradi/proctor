#!/bin/sh
set -eu
rm -rf "/tmp/discover-confirm-new-$PROCTOR_INSTANCE_NAME"
mkdir -p "/tmp/discover-confirm-new-$PROCTOR_INSTANCE_NAME"
printf 'environment: %s\n' "$PROCTOR_INSTANCE_NAME" >"$PROCTOR_INSTANCE_DIR/binding.yaml"
