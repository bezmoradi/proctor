#!/bin/sh
set -eu

APP_IMAGE=unused APP_PORT=0 IDP_PORT=0 \
	docker compose --project-name "$PROCTOR_INSTANCE_NAME" --file "$PWD/proctor/environments/compose.verify.yaml" \
	down --volumes --remove-orphans
