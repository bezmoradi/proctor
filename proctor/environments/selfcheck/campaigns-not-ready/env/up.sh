#!/bin/sh
set -eu
cp "proctor/environments/selfcheck/campaigns-not-ready/environments/closed.yaml" "$PROCTOR_INSTANCE_DIR/binding.yaml"
