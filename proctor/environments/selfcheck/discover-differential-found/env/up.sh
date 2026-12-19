#!/bin/sh
set -eu
impl=${DIFF_IMPL:-x7trunc}
if [ "$impl" = x7broken ]; then
	echo "up: this build can't start" >&2
	exit 1
fi
printf 'DIFF_IMPL=%s\n' "$impl" >"$PROCTOR_ENV_FILE"
cat >"$PROCTOR_INSTANCE_DIR/binding.yaml" <<BINDING
environment: $PROCTOR_INSTANCE_NAME
drivers:
  cli: { IMPL_env: DIFF_IMPL }
BINDING
