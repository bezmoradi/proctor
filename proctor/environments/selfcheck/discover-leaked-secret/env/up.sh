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
routes=${1:-proctor/environments/selfcheck/discover-leaked-secret/environments/routes.yaml}
: >"$dir/http.log"
"$bin/proctor-sim" http --file "$routes" --addr 127.0.0.1:0 >"$dir/http.log" 2>&1 &
echo $! >"$dir/http.pid"
tries=0
port=
while [ -z "$port" ]; do
	port=$(sed -n 's/.*listening on http:\/\/127\.0\.0\.1:\([0-9][0-9]*\).*/\1/p' "$dir/http.log")
	tries=$((tries + 1))
	if [ -z "$port" ] && [ "$tries" -gt 100 ]; then
		echo "up: no address in $dir/http.log" >&2
		cat "$dir/http.log" >&2
		exit 1
	fi
	[ -n "$port" ] || sleep 0.1
done
printf 'LEAK_SIM_URL=http://127.0.0.1:%s\nLEAK_KEY=planted-planted-planted\n' "$port" >"$PROCTOR_ENV_FILE"
cat >"$dir/binding.yaml" <<BINDING
environment: $PROCTOR_INSTANCE_NAME
drivers:
  upstream: { endpoint: "http://127.0.0.1:$port" }
  cli: { SIM_URL_env: LEAK_SIM_URL, KEY_env: LEAK_KEY }
secrets:
  key: { env: LEAK_KEY }
BINDING
