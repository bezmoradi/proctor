#!/bin/sh
dir=$PROCTOR_INSTANCE_DIR
for sim in otel http; do
	if [ -f "$dir/$sim.pid" ]; then
		kill "$(cat "$dir/$sim.pid")" 2>/dev/null || true
	fi
done
