#!/bin/sh
set -eu
rm -rf "/tmp/discover-fault-failures-$PROCTOR_INSTANCE_NAME"
mkdir -p "/tmp/discover-fault-failures-$PROCTOR_INSTANCE_NAME"
exec sh proctor/environments/selfcheck/discover-faults-clean/env/up.sh
