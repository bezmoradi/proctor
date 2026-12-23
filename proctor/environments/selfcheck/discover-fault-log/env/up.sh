#!/bin/sh
set -eu
log=${TMPDIR:-/tmp}/discover-fault-log-$PROCTOR_INSTANCE_NAME.log
: >"$log"
. proctor/environments/selfcheck/discover-faults-clean/env/up.sh
printf 'app_logs: { file: "%s" }\n' "$log" >>"$PROCTOR_INSTANCE_DIR/binding.yaml"
