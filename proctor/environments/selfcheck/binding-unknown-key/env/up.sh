#!/bin/sh
set -eu
printf 'environment: %s\nbase_url: http://127.0.0.1:1\n' "$PROCTOR_INSTANCE_NAME" >"$PROCTOR_INSTANCE_DIR/binding.yaml"
