#!/bin/sh
set -eu
echo "$PPID" >"$PROCTOR_INSTANCE_DIR/runs.pid"
printf 'environment: %s\n' "$PROCTOR_INSTANCE_NAME" >"$PROCTOR_INSTANCE_DIR/binding.yaml"
