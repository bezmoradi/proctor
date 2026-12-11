#!/bin/sh
set -eu
for p in grpc oidc sms slow; do
  f=$PROCTOR_INSTANCE_DIR/$p.pid
  [ -f "$f" ] || continue
  kill "$(cat "$f")" 2>/dev/null || true
  rm -f "$f"
done
docker compose -f examples/drivers/compose.yaml stop
