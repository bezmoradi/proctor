#!/bin/sh
set -eu
dir=$PROCTOR_INSTANCE_DIR
digest=sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa
printf 'INPUTS_API=api-%s\n' "$PROCTOR_INSTANCE_NAME" >"$PROCTOR_ENV_FILE"
printf '#!/bin/sh\nexec "$@"\n' >"$dir/wrapper"
chmod +x "$dir/wrapper"
cat >"$dir/binding.yaml" <<YAML
environment: $PROCTOR_INSTANCE_NAME
drivers:
  cli:
    wrapper: ["$dir/wrapper"]
    TOKEN_env: ${INPUTS_NAME:-INPUTS_TOKEN}
secrets:
  api: { env: INPUTS_API }
image: { built_digest: "$digest", running_digest: "$digest" }
YAML
