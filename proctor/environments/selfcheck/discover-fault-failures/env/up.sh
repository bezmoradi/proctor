#!/bin/sh
set -eu
rm -rf "${TMPDIR:?}/discover-fault-failures-$PROCTOR_INSTANCE_NAME"
mkdir -p "${TMPDIR:?}/discover-fault-failures-$PROCTOR_INSTANCE_NAME"
exec sh proctor/environments/selfcheck/discover-faults-clean/env/up.sh
