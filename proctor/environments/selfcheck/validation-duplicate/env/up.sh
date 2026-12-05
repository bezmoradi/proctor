#!/bin/sh
set -eu
cp "proctor/environments/selfcheck/validation-duplicate/environments/local.yaml" "$PROCTOR_INSTANCE_DIR/binding.yaml"
