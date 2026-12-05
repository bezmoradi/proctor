#!/bin/sh
set -eu
cp "proctor/environments/selfcheck/paths-filters/environments/local.yaml" "$PROCTOR_INSTANCE_DIR/binding.yaml"
