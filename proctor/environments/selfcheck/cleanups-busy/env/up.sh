#!/bin/sh
set -eu
cp "proctor/environments/selfcheck/cleanups-busy/environments/local.yaml" "$PROCTOR_INSTANCE_DIR/binding.yaml"
