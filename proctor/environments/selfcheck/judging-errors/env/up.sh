#!/bin/sh
set -eu
cp "proctor/environments/selfcheck/judging-errors/environments/local.yaml" "$PROCTOR_INSTANCE_DIR/binding.yaml"
