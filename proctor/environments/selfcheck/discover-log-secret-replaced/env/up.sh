#!/bin/sh
set -eu
s=${TMPDIR:-/tmp}/discover-log-secret-replaced-$PROCTOR_INSTANCE_NAME
rm -rf "$s"
mkdir -p "$s"
echo '{"level":"INFO","msg":"starting with planted-planted-planted"}' >"$s/app.log"
printf 'LOG_KEY=planted-planted-planted\nLOG_PASS=second-second-second\n' >"$PROCTOR_ENV_FILE"
printf 'environment: %s\napp_logs: { file: "%s/app.log" }\nsecrets: { key: { env: LOG_KEY }, pass: { env: LOG_PASS } }\n' "$PROCTOR_INSTANCE_NAME" "$s" >"$PROCTOR_INSTANCE_DIR/binding.yaml"
