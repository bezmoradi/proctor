#!/bin/sh
set -eu
printf 'BOB_TOKEN=token-of-bob-0123456789\n' >"$PROCTOR_ENV_FILE"
cat >"$PROCTOR_INSTANCE_DIR/binding.yaml" <<BINDING
environment: $PROCTOR_INSTANCE_NAME
identities:
  bob: { token_env: BOB_TOKEN, values: { id: user-7 } }
BINDING
