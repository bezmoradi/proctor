#!/bin/sh
dir=$PROCTOR_INSTANCE_DIR
[ -f "$dir/http.pid" ] || exit 0
pid=$(cat "$dir/http.pid")
kill "$pid" 2>/dev/null || exit 0
tries=0
while kill -0 "$pid" 2>/dev/null; do
	tries=$((tries + 1))
	if [ "$tries" -gt 100 ]; then
		echo "down: proctor-sim $pid didn't stop" >&2
		exit 1
	fi
	sleep 0.1
done
