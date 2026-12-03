#!/bin/sh
set -eu
echo "up builds from $PWD for ${PROCTOR_MUTANT:-a run}"
cp proctor/environments/selfcheck/diffmut-app/labels.txt "$PROCTOR_INSTANCE_DIR/labels.txt"
printf 'BUILT_LABELS=%s\n' "$PROCTOR_INSTANCE_DIR/labels.txt" >>"$PROCTOR_ENV_FILE"
printf 'environment: %s\ndrivers:\n  cli: { BUILT_LABELS_env: BUILT_LABELS }\n' "$PROCTOR_INSTANCE_NAME" >"$PROCTOR_INSTANCE_DIR/binding.yaml"
