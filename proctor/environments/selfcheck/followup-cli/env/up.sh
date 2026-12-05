#!/bin/sh
set -eu
cp "proctor/environments/selfcheck/followup-cli/environments/local.yaml" "$PROCTOR_INSTANCE_DIR/binding.yaml"
