#!/bin/sh
dir=$PROCTOR_INSTANCE_DIR
if [ -f "$dir/mcp.pid" ]; then
	kill "$(cat "$dir/mcp.pid")" 2>/dev/null || true
fi
