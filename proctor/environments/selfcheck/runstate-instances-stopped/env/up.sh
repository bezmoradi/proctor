#!/bin/sh
set -eu
ready=""
if [ "$PROCTOR_INSTANCE" = 2 ]; then
  ready="    ready_path: /readyz"
fi
cat >"$PROCTOR_INSTANCE_DIR/binding.yaml" <<YAML
environment: $PROCTOR_INSTANCE_NAME
drivers:
  http:
    base_url: http://127.0.0.1:9
    user_agent: proctor-selfcheck/0
$ready
YAML
