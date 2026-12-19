#!/bin/sh
dir=$PROCTOR_INSTANCE_DIR
for pid in "$dir/ws.pid" "$dir/wss.pid"; do
	if [ -f "$pid" ]; then
		p=$(cat "$pid")
		kill "$p" 2>/dev/null || true
		n=0
		while kill -0 "$p" 2>/dev/null; do
			n=$((n + 1))
			[ "$n" -le 100 ] || exit 1
			sleep 0.1
		done
	fi
done
