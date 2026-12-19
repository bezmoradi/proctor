#!/bin/sh
set -eu
command -v docker >/dev/null || { echo "up.sh needs docker on PATH" >&2; exit 1; }
offset=$(( (PROCTOR_INSTANCE - 1) * 10 ))
export SAMPLE_APP_PORT=$((20480 + offset)) SAMPLE_DB_PORT=$((21480 + offset)) SAMPLE_KAFKA_PORT=$((22480 + offset))
export SAMPLE_OTEL_PORT=$((23480 + offset)) SAMPLE_AVATARS_PORT=$((24480 + offset))
docker compose -p "proctor-driver-python-$PROCTOR_INSTANCE" -f examples/sample/compose.yaml up -d --build --wait app
cat >"$PROCTOR_INSTANCE_DIR/binding.yaml" <<EOF2
environment: local
drivers:
  status:
    base_url: http://127.0.0.1:$SAMPLE_APP_PORT
EOF2
