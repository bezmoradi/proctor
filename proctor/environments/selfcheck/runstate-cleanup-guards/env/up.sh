#!/bin/sh
set -eu
cp "proctor/environments/selfcheck/runstate-cleanup-guards/environments/local.yaml" "$PROCTOR_INSTANCE_DIR/binding.yaml"
