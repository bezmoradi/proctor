#!/bin/sh
set -eu
sandbox=$(dirname "$(command -v proctor)")/proctor-sandbox
cat >"$PROCTOR_INSTANCE_DIR/binding.yaml" <<YAML
environment: selfcheck
drivers:
  wrapped: { wrapper: [/usr/bin/env] }
  sandboxed: { wrapper: ["$sandbox", --image, "docker.io/library/debian@sha256:0000000000000000000000000000000000000000000000000000000000000000", --] }
YAML
