#!/bin/sh
set -eu
cp "proctor/environments/selfcheck/run-only-cases/environments/local.yaml" "$PROCTOR_INSTANCE_DIR/binding.yaml"
