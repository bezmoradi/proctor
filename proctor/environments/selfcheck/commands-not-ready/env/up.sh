#!/bin/sh
set -eu
cp "proctor/environments/selfcheck/commands-not-ready/environments/closed.yaml" "$PROCTOR_INSTANCE_DIR/binding.yaml"
