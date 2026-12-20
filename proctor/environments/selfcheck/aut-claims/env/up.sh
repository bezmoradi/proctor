#!/bin/sh
set -eu
cp "proctor/environments/selfcheck/aut-claims/environments/local.yaml" "$PROCTOR_INSTANCE_DIR/binding.yaml"
