#!/bin/sh
dir=$PROCTOR_INSTANCE_DIR
for pid in "$dir/ws.pid" "$dir/wss.pid"; do
	if [ -f "$pid" ]; then
		kill "$(cat "$pid")" 2>/dev/null || true
	fi
done
