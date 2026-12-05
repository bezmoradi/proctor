#!/bin/sh
set -eu
case "${SELFCHECK_ENV_FILE:-}" in
  vars | twice) cp "proctor/environments/selfcheck/envfile/environments/$SELFCHECK_ENV_FILE.env" "$PROCTOR_ENV_FILE" ;;
esac
cp proctor/environments/selfcheck/envfile/environments/local.yaml "$PROCTOR_INSTANCE_DIR/binding.yaml"
