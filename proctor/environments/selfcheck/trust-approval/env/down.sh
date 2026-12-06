#!/bin/sh
dir=$PROCTOR_INSTANCE_DIR
if [ -f "$dir/http.pid" ]; then
	kill "$(cat "$dir/http.pid")" 2>/dev/null || true
fi
