#!/bin/sh
set -eu
umask 077

missing=
for tool in docker curl; do
  command -v "$tool" >/dev/null || missing="$missing $tool"
done
[ -z "$missing" ] || { echo "up.sh needs these on PATH:$missing" >&2; exit 1; }

n=$PROCTOR_INSTANCE
offset=$(( (n - 1) * 10 ))
export SAMPLE_APP_PORT=$((18480 + offset)) SAMPLE_DB_PORT=$((15480 + offset)) SAMPLE_KAFKA_PORT=$((19480 + offset))
export SAMPLE_OTEL_PORT=$((14318 + offset)) SAMPLE_AVATARS_PORT=$((16480 + offset))
project=proctor-sample
[ "$n" = 1 ] || project=proctor-sample-$n

if [ -n "${APP_IMAGE:-}" ]; then
  docker image inspect "$APP_IMAGE" >/dev/null 2>&1 || { echo "APP_IMAGE $APP_IMAGE isn't a local image; build it first, such as with docker build -t $APP_IMAGE examples/sample" >&2; exit 1; }
  compose="docker compose -p $project -f examples/sample/compose.yaml -f examples/sample/compose.reference.yaml"
  $compose build otel avatars
  $compose up -d --no-build --wait
else
  docker compose -p "$project" -f examples/sample/compose.yaml up -d --build --wait
fi

token=$(curl -fsS --retry 10 --retry-all-errors --retry-delay 1 -X POST "http://127.0.0.1:$SAMPLE_APP_PORT/login" \
  -H 'Content-Type: application/json' -d '{"username":"admin","password":"sample-demo-password"}' |
  sed -n 's/.*"token":"\([^"]*\)".*/\1/p')
[ -n "$token" ] || { echo "POST /login returned no token" >&2; exit 1; }
{
  printf 'SAMPLE_TOKEN=%s\n' "$token"
  printf 'SAMPLE_DB_DSN=postgres://proctor_reader@127.0.0.1:%s/sample?sslmode=disable\n' "$SAMPLE_DB_PORT"
} >"$PROCTOR_ENV_FILE"

cat >"$PROCTOR_INSTANCE_DIR/binding.yaml" <<EOF2
environment: local
drivers:
  http:
    base_url: http://127.0.0.1:$SAMPLE_APP_PORT
    user_agent: proctor-sample/0
    ready_path: /readyz
  db:
    app_dsn_env: SAMPLE_DB_DSN
  otel:
    endpoint: http://127.0.0.1:$SAMPLE_OTEL_PORT
  kafka:
    bootstrap_servers: ["127.0.0.1:$SAMPLE_KAFKA_PORT"]
  avatars:
    endpoint: http://127.0.0.1:$SAMPLE_AVATARS_PORT
identities:
  admin:
    token_env: SAMPLE_TOKEN
app_logs:
  otel: http://127.0.0.1:$SAMPLE_OTEL_PORT
EOF2
