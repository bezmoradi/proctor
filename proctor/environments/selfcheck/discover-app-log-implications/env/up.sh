#!/bin/sh
set -eu
s=${TMPDIR:-/tmp}/discover-app-log-implications-$PROCTOR_INSTANCE_NAME
rm -rf "$s"
mkdir -p "$s"
: >"$s/app.log"
printf 'environment: %s\napp_logs: { file: "%s/app.log" }\n' "$PROCTOR_INSTANCE_NAME" "$s" >"$PROCTOR_INSTANCE_DIR/binding.yaml"
