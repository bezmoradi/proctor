#!/bin/sh
set -eu
rm -f "$PROCTOR_INSTANCE_DIR/started"
printf 'environment: %s\ndrivers:\n  slow: { started: "%s" }\n' "$PROCTOR_INSTANCE_NAME" "$PROCTOR_INSTANCE_DIR/started" >"$PROCTOR_INSTANCE_DIR/binding.yaml"
