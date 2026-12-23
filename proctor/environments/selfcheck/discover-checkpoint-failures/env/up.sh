#!/bin/sh
set -eu
rm -rf "/tmp/discover-checkpoint-failures-$PROCTOR_INSTANCE_NAME"
mkdir -p "/tmp/discover-checkpoint-failures-$PROCTOR_INSTANCE_NAME"
printf 'environment: %s\n' "$PROCTOR_INSTANCE_NAME" >"$PROCTOR_INSTANCE_DIR/binding.yaml"
