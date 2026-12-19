#!/bin/sh
set -eu
marker="$(dirname "$PROCTOR_INSTANCE_DIR")/up.started"
rm -f "$marker"
mkdir "$marker"
: >"$marker/held"
