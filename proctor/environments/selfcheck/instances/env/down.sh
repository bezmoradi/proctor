#!/bin/sh
d=${TMPDIR:-/tmp}
rm -f "$d/proctor-selfcheck-$PROCTOR_INSTANCE_NAME" "$d/proctor-selfcheck-$PROCTOR_INSTANCE_NAME.stamp"
