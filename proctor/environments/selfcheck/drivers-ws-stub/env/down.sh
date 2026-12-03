#!/bin/sh
dir=$PROCTOR_INSTANCE_DIR
if [ -f "$dir/ws.pid" ]; then
	kill "$(cat "$dir/ws.pid")" 2>/dev/null || true
fi
