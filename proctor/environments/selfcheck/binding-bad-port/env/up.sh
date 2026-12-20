#!/bin/sh
set -eu
cat >"$PROCTOR_INSTANCE_DIR/binding.yaml" <<'BINDING'
environment: local
drivers:
  api:
    base_url: http://127.0.0.1:99999
    user_agent: proctor-selfcheck/0
    ready_path: /healthz
BINDING
