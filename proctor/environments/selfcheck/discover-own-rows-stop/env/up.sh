#!/bin/sh
set -eu
: >"$PROCTOR_INSTANCE_DIR/runs"
printf 'environment: %s\ndrivers:\n  tiring: { runs: "%s" }\n' "$PROCTOR_INSTANCE_NAME" "$PROCTOR_INSTANCE_DIR/runs" >"$PROCTOR_INSTANCE_DIR/binding.yaml"
