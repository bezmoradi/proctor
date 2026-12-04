#!/bin/sh
set -eu
. app/test.env
export ROLE_SYNC
docker compose -f compose.yaml up -d --build
