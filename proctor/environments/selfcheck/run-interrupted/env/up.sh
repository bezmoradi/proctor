#!/bin/sh
set -eu
cp "proctor/environments/selfcheck/run-interrupted/environments/local.yaml" "$PROCTOR_INSTANCE_DIR/binding.yaml"
