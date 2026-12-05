#!/bin/sh
set -eu
cp "proctor/environments/selfcheck/tables-steps/environments/local.yaml" "$PROCTOR_INSTANCE_DIR/binding.yaml"
