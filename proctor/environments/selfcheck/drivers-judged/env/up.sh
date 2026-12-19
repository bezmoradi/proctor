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
: >"$dir/otel.log"
"$bin/proctor-sim" otel --addr 127.0.0.1:0 >"$dir/otel.log" 2>&1 &
echo $! >"$dir/otel.pid"
: >"$dir/http.log"
"$bin/proctor-sim" http --file proctor/environments/selfcheck/drivers-judged/environments/routes.yaml --addr 127.0.0.1:0 >"$dir/http.log" 2>&1 &
echo $! >"$dir/http.pid"
port() {
	tries=0
	while :; do
		found=$(sed -n 's/.*listening on https*:\/\/127\.0\.0\.1:\([0-9][0-9]*\).*/\1/p' "$1")
		if [ -n "$found" ]; then
			echo "$found"
			return
		fi
		tries=$((tries + 1))
		if [ "$tries" -gt 100 ]; then
			echo "up: no address in $1" >&2
			cat "$1" >&2
			exit 1
		fi
		sleep 0.1
	done
}
otel=$(port "$dir/otel.log")
http=$(port "$dir/http.log")
secret=$(od -An -N16 -tx1 /dev/urandom | tr -d ' \n')
token=$(od -An -N16 -tx1 /dev/urandom | tr -d ' \n')
printf 'DRIVERS_SECRET=drivers-secret-%s\nDRIVERS_TOKEN=drivers-token-%s\nDRIVERS_SIM_URL=http://127.0.0.1:%s\n' "$secret" "$token" "$http" >"$PROCTOR_ENV_FILE"
cat >"$dir/binding.yaml" <<BINDING
environment: $PROCTOR_INSTANCE_NAME
secrets:
  leak: { env: DRIVERS_SECRET }
drivers:
  app: { base_url: "http://127.0.0.1:$http", user_agent: proctor-selfcheck }
  otlp: { base_url: "http://127.0.0.1:$otel", user_agent: proctor-selfcheck }
  otel: { endpoint: "http://127.0.0.1:$otel" }
  vendor: { endpoint: "http://127.0.0.1:$http" }
  cli: { TOKEN_env: DRIVERS_TOKEN, SIM_URL_env: DRIVERS_SIM_URL }
BINDING
