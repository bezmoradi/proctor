#!/bin/sh
set -eu
s="/tmp/runstate-inv-$PROCTOR_INSTANCE_NAME"
rm -rf "$s"
mkdir -p "$s"
: >"$s/left"
printf '#!/bin/sh\necho ok\n' >"$s/probe"
chmod 0755 "$s/probe"
printf 'environment: %s\n' "$PROCTOR_INSTANCE_NAME" >"$PROCTOR_INSTANCE_DIR/binding.yaml"
