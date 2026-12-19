#!/bin/sh
set -eu
project=proctor-sample
[ "$PROCTOR_INSTANCE" = 1 ] || project=proctor-sample-$PROCTOR_INSTANCE
docker compose -p "$project" -f examples/sample/compose.yaml down -v --remove-orphans
