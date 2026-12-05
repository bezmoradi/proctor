#!/bin/sh
set -eu
cp "proctor/environments/selfcheck/cleanups/environments/local.yaml" "$PROCTOR_INSTANCE_DIR/binding.yaml"
