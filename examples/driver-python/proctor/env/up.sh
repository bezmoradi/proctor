#!/bin/sh
set -eu
command -v docker >/dev/null || { echo "up.sh needs docker on PATH" >&2; exit 1; }
docker compose -p proctor-sample -f examples/sample/compose.yaml up -d --build --wait app
cat >"$PROCTOR_INSTANCE_DIR/binding.yaml" <<'EOF'
environment: local
drivers:
  status:
    base_url: http://127.0.0.1:18480
EOF
