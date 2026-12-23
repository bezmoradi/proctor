#!/bin/sh
set -eu
s="$PROCTOR_INSTANCE_DIR/state"
rm -rf "$s"
mkdir -p "$s"
: >"$s/left"
ln -s /bin/echo "$s/probe"
printf 'environment: %s\n' "$PROCTOR_INSTANCE_NAME" >"$PROCTOR_INSTANCE_DIR/binding.yaml"
