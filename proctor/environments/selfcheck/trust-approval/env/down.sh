#!/bin/sh
dir=$PROCTOR_INSTANCE_DIR
if [ -f "$dir/http.pid" ]; then
	p=$(cat "$dir/http.pid")
	kill "$p" 2>/dev/null || true
	n=0
	while kill -0 "$p" 2>/dev/null; do
		n=$((n + 1))
		[ "$n" -le 100 ] || exit 1
		sleep 0.1
	done
fi
