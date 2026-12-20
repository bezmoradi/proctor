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
: >"$dir/http.log"
"$bin/proctor-sim" http --file proctor/environments/selfcheck/drivers-fake-scope/environments/routes.yaml --addr 127.0.0.1:0 >"$dir/http.log" 2>&1 &
echo $! >"$dir/http.pid"
tries=0
while :; do
	http=$(sed -n 's/.*listening on http:\/\/127\.0\.0\.1:\([0-9][0-9]*\).*/\1/p' "$dir/http.log")
	[ -z "$http" ] || break
	tries=$((tries + 1))
	if [ "$tries" -gt 100 ]; then
		echo "up: no address in $dir/http.log" >&2
		cat "$dir/http.log" >&2
		exit 1
	fi
	sleep 0.1
done
secret=$(od -An -N16 -tx1 /dev/urandom | tr -d ' \n')
printf 'SCOPE_SECRET=scope-secret-%s\nSCOPE_SIM_URL=http://127.0.0.1:%s\n' "$secret" "$http" >"$PROCTOR_ENV_FILE"
cat >"$dir/binding.yaml" <<BINDING
environment: $PROCTOR_INSTANCE_NAME
secrets:
  leak: { env: SCOPE_SECRET }
drivers:
  app: { base_url: "http://127.0.0.1:$http", user_agent: proctor-selfcheck }
  vendor: { endpoint: "http://127.0.0.1:$http" }
  cli: { SIM_URL_env: SCOPE_SIM_URL }
BINDING
