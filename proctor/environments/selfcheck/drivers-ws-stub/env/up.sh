#!/bin/sh
set -eu
if exe=$(readlink "/proc/$PPID/exe" 2>/dev/null); then
	bin=$(dirname "$exe")
else
	bin=$(dirname "$(command -v proctor-sim-ws)")
fi
if [ ! -x "$bin/proctor-sim-ws" ]; then
	echo "up: proctor-sim-ws isn't in $bin" >&2
	exit 1
fi
dir=$PROCTOR_INSTANCE_DIR
"$bin/proctor-sim-ws" --routes proctor/environments/selfcheck/drivers-ws/environments/stream.yaml --addr 127.0.0.1:0 >"$dir/ws.log" 2>&1 &
echo $! >"$dir/ws.pid"
tries=0
while :; do
	port=$(sed -n 's/.*listening on ws:\/\/127\.0\.0\.1:\([0-9][0-9]*\).*/\1/p' "$dir/ws.log")
	[ -z "$port" ] || break
	tries=$((tries + 1))
	if [ "$tries" -gt 100 ]; then
		echo "up: no address in $dir/ws.log" >&2
		cat "$dir/ws.log" >&2
		exit 1
	fi
	sleep 0.1
done
cat >"$dir/binding.yaml" <<BINDING
environment: $PROCTOR_INSTANCE_NAME
disposable: true
drivers:
  payments: { endpoint: "http://127.0.0.1:$port" }
BINDING
