#!/bin/sh
set -eu
umask 077

missing=
for tool in docker curl; do
  command -v "$tool" >/dev/null || missing="$missing $tool"
done
[ -z "$missing" ] || { echo "up.sh needs these on PATH:$missing" >&2; exit 1; }

docker compose -p proctor-sample -f examples/sample/compose.yaml up -d --build --wait

token=$(curl -fsS --retry 10 --retry-all-errors --retry-delay 1 -X POST http://127.0.0.1:18480/login \
  -H 'Content-Type: application/json' -d '{"username":"admin","password":"sample-demo-password"}' |
  sed -n 's/.*"token":"\([^"]*\)".*/\1/p')
[ -n "$token" ] || { echo "POST /login returned no token" >&2; exit 1; }
{
  printf 'SAMPLE_TOKEN=%s\n' "$token"
  printf 'SAMPLE_DB_DSN=%s\n' 'postgres://proctor_reader@127.0.0.1:15480/sample?sslmode=disable'
} >"$PROCTOR_ENV_FILE"

cat >"$PROCTOR_INSTANCE_DIR/binding.yaml" <<'EOF'
environment: local
drivers:
  http:
    base_url: http://127.0.0.1:18480
    user_agent: proctor-sample/0
    ready_path: /readyz
  db:
    app_dsn_env: SAMPLE_DB_DSN
  otel:
    endpoint: http://127.0.0.1:14318
  kafka:
    bootstrap_servers: ["127.0.0.1:19480"]
identities:
  admin:
    token_env: SAMPLE_TOKEN
app_logs:
  otel: http://127.0.0.1:14318
EOF
