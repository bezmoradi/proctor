#!/bin/sh
set -eu
d=${TMPDIR:-/tmp}
s="$d/runstate-secrets-$PROCTOR_INSTANCE_NAME"
rm -rf "$s"
mkdir -p "$s"
printf 'rs~token~4711\n' >"$s/token"
printf 'rs~secret~4713\n' >"$s/secret"
printf 'code=rs~code~4714\n' >"$s/code"
printf 'code=rs~late~4715\n' >"$s/late"
printf '{"password":"rs~pathpw~4716"}\n' >"$s/pathpw"
printf '{"headers":{"Authorization":["Bearer rs~authz~4717"]}}\n' >"$s/authz"
{
  printf 'RUNSTATE_TOKEN=rs~token~4711\n'
  printf 'RUNSTATE_PW=rs~pw~4712\n'
  printf 'RUNSTATE_SECRET=rs~secret~4713\n'
} >"$PROCTOR_ENV_FILE"
sim=$(command -v proctor-sim || true)
if [ -z "$sim" ] && [ -r "/proc/$PPID/exe" ]; then
  sim=$(dirname "$(readlink "/proc/$PPID/exe")")/proctor-sim
fi
: >"$s/sim.log"
"$sim" otel --addr 127.0.0.1:0 >"$s/sim.log" 2>&1 &
echo $! >"$s/sim.pid"
addr=
n=0
while [ -z "$addr" ] && [ $n -lt 100 ]; do
  addr=$(sed -n 's|.*listening on http://\([0-9.:]*\) .*|\1|p' "$s/sim.log")
  [ -n "$addr" ] || sleep 0.1
  n=$((n + 1))
done
[ -n "$addr" ] || { cat "$s/sim.log"; exit 1; }
printf 'http://%s\n' "$addr" >"$s/endpoint"
cat >"$PROCTOR_INSTANCE_DIR/binding.yaml" <<YAML
environment: $PROCTOR_INSTANCE_NAME
identities:
  alice: { token_env: RUNSTATE_TOKEN }
secrets:
  api: { env: RUNSTATE_SECRET }
drivers:
  cli: { PW_env: RUNSTATE_PW }
  otel: { endpoint: "http://$addr" }
YAML
