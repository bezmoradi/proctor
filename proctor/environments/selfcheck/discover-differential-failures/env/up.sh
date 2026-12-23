#!/bin/sh
set -eu
printf 'SPLIT_IMPL=%s\n' "${SPLIT_IMPL:-fast}" >"$PROCTOR_ENV_FILE"
cat >"$PROCTOR_INSTANCE_DIR/binding.yaml" <<BINDING
environment: $PROCTOR_INSTANCE_NAME
drivers:
  cli: { IMPL_env: SPLIT_IMPL }
BINDING
