#!/bin/sh
set -eu
cp "proctor/environments/selfcheck/runstate-silent/environments/local.yaml" "$PROCTOR_INSTANCE_DIR/binding.yaml"
