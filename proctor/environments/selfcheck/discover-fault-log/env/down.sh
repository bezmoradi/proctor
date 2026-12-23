#!/bin/sh
rm -f "${TMPDIR:-/tmp}/discover-fault-log-$PROCTOR_INSTANCE_NAME.log"
exec sh proctor/environments/selfcheck/discover-faults-clean/env/down.sh
