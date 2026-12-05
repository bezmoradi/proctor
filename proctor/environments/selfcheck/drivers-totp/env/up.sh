#!/bin/sh
set -eu
cp "proctor/environments/selfcheck/drivers-totp/environments/local.yaml" "$PROCTOR_INSTANCE_DIR/binding.yaml"
