#!/bin/sh
rm -rf "${TMPDIR:?}/discover-fault-failures-$PROCTOR_INSTANCE_NAME"
exec sh proctor/environments/selfcheck/discover-faults-clean/env/down.sh
