#!/bin/sh
set -eu
cp "proctor/environments/selfcheck/run-interrupted-mid/environments/local.yaml" "$PROCTOR_INSTANCE_DIR/binding.yaml"
