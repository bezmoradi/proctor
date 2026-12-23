#!/bin/sh
d=${TMPDIR:-/tmp}
rm -f "$d/proctor-selfcheck-$PROCTOR_INSTANCE_NAME" "$d/proctor-selfcheck-$PROCTOR_INSTANCE_NAME.stamp"
sleep 0.3 >/dev/null 2>&1 &
