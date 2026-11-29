#!/bin/sh
set -eu
d=${TMPDIR:-/tmp}
s="$d/logsecrets-$PROCTOR_INSTANCE_NAME"
rm -rf "$s"
mkdir -p "$s"
printf '{"level":"INFO","msg":"starting with ls~pw~0123456789"}\n' >"$s/app.log"
printf 'LOGSECRETS_PW=ls~pw~0123456789\n' >"$PROCTOR_ENV_FILE"
printf 'environment: %s\napp_logs: { file: "%s/app.log" }\ndrivers:\n  cli: { PW_env: LOGSECRETS_PW }\n' "$PROCTOR_INSTANCE_NAME" "$s" >"$PROCTOR_INSTANCE_DIR/binding.yaml"
