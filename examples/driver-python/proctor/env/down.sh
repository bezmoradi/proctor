#!/bin/sh
set -eu
docker compose -p "proctor-driver-python-$PROCTOR_INSTANCE" -f examples/sample/compose.yaml down -v --remove-orphans
