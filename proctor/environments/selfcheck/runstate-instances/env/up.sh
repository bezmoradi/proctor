#!/bin/sh
set -eu
if [ "$PROCTOR_INSTANCE" = 3 ]; then
  echo "instance 3 refuses to start"
  exit 1
fi
printf 'environment: %s\n' "$PROCTOR_INSTANCE_NAME" >"$PROCTOR_INSTANCE_DIR/binding.yaml"
