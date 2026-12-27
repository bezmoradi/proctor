#!/bin/sh
set -eu
named=rs-named-by-secret-4718
ln -sf "$(command -v sh)" "$PROCTOR_INSTANCE_DIR/$named"
printf 'SILENT_NAMED=%s\n' "$named" >"$PROCTOR_ENV_FILE"
printf 'environment: selfcheck\ndrivers:\n  cli: { NAMED_env: SILENT_NAMED }\n' >"$PROCTOR_INSTANCE_DIR/binding.yaml"
