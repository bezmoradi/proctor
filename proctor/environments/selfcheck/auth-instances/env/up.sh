#!/bin/sh
set -eu
dir=$PROCTOR_INSTANCE_DIR
digest=sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa
if [ "${SELFCHECK_OTHER_BUILD:-}" = "$PROCTOR_INSTANCE" ]; then
	digest=sha256:bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb
fi
printf '#!/bin/sh\nexec "$@"\n' >"$dir/wrapper"
chmod +x "$dir/wrapper"
cat >"$dir/binding.yaml" <<YAML
environment: $PROCTOR_INSTANCE_NAME
drivers:
  cli:
    wrapper: ["$dir/wrapper"]
image: { built_digest: "$digest", running_digest: "$digest" }
YAML
