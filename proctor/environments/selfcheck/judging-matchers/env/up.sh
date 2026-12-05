#!/bin/sh
set -eu
cp "proctor/environments/selfcheck/judging-matchers/environments/local.yaml" "$PROCTOR_INSTANCE_DIR/binding.yaml"
