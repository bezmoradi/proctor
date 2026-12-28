#!/bin/sh
: "${tmp:?}"
port_of() {
	n=0
	while ! grep -q 'listening on' "$1"; do
		n=$((n + 1))
		[ "$n" -lt 100 ] || exit 9
		sleep 0.1
	done
	sed -n 's/.*listening on http:\/\/127\.0\.0\.1:\([0-9][0-9]*\).*/\1/p' "$1"
}

github() {
	[ -z "${pid:-}" ] || kill "$pid"
	printf 'version: 1\nroutes:\n%s\n' "$1" >"$tmp/routes.yaml"
	: >"$tmp/sim.log"
	"$(dirname "$(command -v proctor)")/proctor-sim" http --file "$tmp/routes.yaml" --addr 127.0.0.1:0 >"$tmp/sim.log" 2>&1 &
	pid=$!
	port=$(port_of "$tmp/sim.log")
	export GITHUB_API_URL="http://127.0.0.1:$port" ACTIONS_ID_TOKEN_REQUEST_URL="http://127.0.0.1:$port/token" ACTIONS_ID_TOKEN_REQUEST_TOKEN=t
}
trap '[ -z "${pid:-}" ] || kill "$pid"; rm -rf "$tmp"' EXIT
export GITHUB_REPOSITORY=o/r GITHUB_TOKEN=x
