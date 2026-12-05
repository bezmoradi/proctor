#!/bin/sh
set -eu

envdir=$(cd "$(dirname "$0")/../environments" && pwd)
failed=0

pidfile=$PROCTOR_INSTANCE_DIR/status.pid
if [ -f "$pidfile" ]; then
	pid=$(cat "$pidfile")
	if ps -p "$pid" -o args= 2>/dev/null | grep -q 'proctor-sim http'; then
		kill "$pid" || failed=1
	fi
	rm -f "$pidfile"
fi

EMULATOR_PORT=$((${ENV_EXAMPLE_PORT_BASE:-20000} + (PROCTOR_INSTANCE - 1) * 100)) \
	docker compose --project-name "$PROCTOR_INSTANCE_NAME" --file "$envdir/aws.compose.yaml" \
	down --volumes --remove-orphans || failed=1

exit "$failed"
