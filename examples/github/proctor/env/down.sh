#!/bin/sh
set -eu

here=$(cd "$(dirname "$0")" && pwd)
APP_IMAGE=unused APP_PORT=0 IDP_PORT=0 \
	docker compose --project-name "$PROCTOR_INSTANCE_NAME" --file "$here/../environments/compose.verify.yaml" \
	down --volumes --remove-orphans
