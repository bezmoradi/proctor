#!/bin/sh
set -eu
docker compose -p proctor-sample -f examples/sample/compose.yaml down -v --remove-orphans
