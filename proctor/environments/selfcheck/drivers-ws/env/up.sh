#!/bin/sh
set -eu
if exe=$(readlink "/proc/$PPID/exe" 2>/dev/null); then
	bin=$(dirname "$exe")
else
	bin=$(dirname "$(command -v proctor-sim)")
fi
if [ ! -x "$bin/proctor-sim" ]; then
	echo "up: proctor-sim isn't in $bin" >&2
	exit 1
fi
dir=$PROCTOR_INSTANCE_DIR
routes=proctor/environments/selfcheck/drivers-ws/environments/stream.yaml
: >"$dir/ws.log"
"$bin/proctor-sim" ws --file "$routes" --addr 127.0.0.1:0 >"$dir/ws.log" 2>&1 &
echo $! >"$dir/ws.pid"
: >"$dir/wss.log"
"$bin/proctor-sim" ws --file "$routes" --addr 127.0.0.1:0 --tls-name 127.0.0.1 --ca-out "$dir/ca.pem" >"$dir/wss.log" 2>&1 &
echo $! >"$dir/wss.pid"
listening() {
	tries=0
	while :; do
		port=$(sed -n "s/.*listening on $1:\/\/127\.0\.0\.1:\([0-9][0-9]*\).*/\1/p" "$2")
		[ -z "$port" ] || break
		tries=$((tries + 1))
		if [ "$tries" -gt 100 ]; then
			echo "up: no address in $2" >&2
			cat "$2" >&2
			exit 1
		fi
		sleep 0.1
	done
	echo "$port"
}
port=$(listening ws "$dir/ws.log")
tlsport=$(listening wss "$dir/wss.log")
cat >"$dir/binding.yaml" <<BINDING
environment: $PROCTOR_INSTANCE_NAME
drivers:
  app: { base_url: "ws://127.0.0.1:$port" }
  stream: { endpoint: "http://127.0.0.1:$port" }
  secure: { base_url: "wss://127.0.0.1:$tlsport", ca_bundle: "$dir/ca.pem" }
  securestream: { endpoint: "https://127.0.0.1:$tlsport", ca_bundle: "$dir/ca.pem" }
BINDING
