#!/bin/sh
set -u
if [ -f "$PROCTOR_INSTANCE_DIR/http.pid" ]; then
	kill "$(cat "$PROCTOR_INSTANCE_DIR/http.pid")" 2>/dev/null
fi
exit 0
