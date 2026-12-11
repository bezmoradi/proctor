#!/bin/sh
set -eu
cp "proctor/environments/selfcheck/drivers-cli-keeper/environments/local.yaml" "$PROCTOR_INSTANCE_DIR/binding.yaml"
