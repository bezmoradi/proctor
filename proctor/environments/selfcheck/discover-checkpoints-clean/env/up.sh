#!/bin/sh
set -eu
d="${TMPDIR:?}/discover-ledger-$PROCTOR_INSTANCE_NAME"
rm -rf "$d"
mkdir -p "$d"
printf 'environment: %s\n' "$PROCTOR_INSTANCE_NAME" >"$PROCTOR_INSTANCE_DIR/binding.yaml"
