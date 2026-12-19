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
: >"$dir/mcp.log"
"$bin/proctor-sim" mcp --file proctor/environments/selfcheck/drivers-mcp-sim/environments/sim.yaml --addr 127.0.0.1:0 >"$dir/mcp.log" 2>&1 &
echo $! >"$dir/mcp.pid"
tries=0
while :; do
	port=$(sed -n 's/.*listening on http:\/\/127\.0\.0\.1:\([0-9][0-9]*\),.*/\1/p' "$dir/mcp.log")
	[ -z "$port" ] || break
	tries=$((tries + 1))
	if [ "$tries" -gt 100 ]; then
		echo "up: no address in $dir/mcp.log" >&2
		cat "$dir/mcp.log" >&2
		exit 1
	fi
	sleep 0.1
done
cat >"$dir/binding.yaml" <<BINDING
environment: $PROCTOR_INSTANCE_NAME
drivers:
  app: { base_url: "http://127.0.0.1:$port", user_agent: proctor-selfcheck }
  notes: { endpoint: "http://127.0.0.1:$port" }
  relay: { values: { MCP_SIM_URL: "http://127.0.0.1:$port" } }
BINDING
