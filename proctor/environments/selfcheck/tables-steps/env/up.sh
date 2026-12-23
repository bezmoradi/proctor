#!/bin/sh
set -eu
cat >"$PROCTOR_INSTANCE_DIR/binding.yaml" <<YAML
environment: local
drivers:
  cli:
    values: { WORK: "$PROCTOR_INSTANCE_DIR/state" }
YAML
