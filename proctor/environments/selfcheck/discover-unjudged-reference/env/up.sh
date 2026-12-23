#!/bin/sh
set -eu
printf 'HALL_LIMIT=%s\n' "${HALL_LIMIT:-40}" >"$PROCTOR_ENV_FILE"
cat >"$PROCTOR_INSTANCE_DIR/binding.yaml" <<BINDING
environment: $PROCTOR_INSTANCE_NAME
drivers:
  cli: { LIMIT_env: HALL_LIMIT }
BINDING
