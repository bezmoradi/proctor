#!/bin/sh
cat >"$PROCTOR_INSTANCE_DIR/binding.yaml" <<Y
environment: logs-ready
drivers:
  http: { base_url: http://127.0.0.1:9, user_agent: selfcheck, ready_path: /up }
Y
