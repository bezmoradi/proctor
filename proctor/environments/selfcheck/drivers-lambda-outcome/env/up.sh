#!/bin/sh
set -eu
dir=$PROCTOR_INSTANCE_DIR
if exe=$(readlink "/proc/$PPID/exe" 2>/dev/null); then
	bin=$(dirname "$exe")
else
	bin=$(dirname "$(command -v proctor-sim)")
fi
: >"$dir/http.log"
"$bin/proctor-sim" http --file proctor/environments/selfcheck/drivers-lambda-outcome/environments/emulator.yaml --addr 127.0.0.1:0 >"$dir/http.log" 2>&1 &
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
printf 'environment: %s\ndrivers:\n  lambda: { functions: { late: { endpoint: "http://127.0.0.1:%s" } } }\n' "$PROCTOR_INSTANCE_NAME" "$port" >"$dir/binding.yaml"
