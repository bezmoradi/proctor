#!/bin/sh
d=${TMPDIR:-/tmp}
s="$d/runstate-secrets-$PROCTOR_INSTANCE_NAME"
[ -f "$s/sim.pid" ] && kill "$(cat "$s/sim.pid")" 2>/dev/null
rm -rf "$s"
exit 0
