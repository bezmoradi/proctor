#!/bin/sh
set -eu
cat >"$PROCTOR_INSTANCE_DIR/binding.yaml" <<'YAML'
environment: local
drivers:
  cli:
    PROCTOR_NO_UPDATE_CHECK_env: PROCTOR_NO_UPDATE_CHECK
YAML
