#!/bin/sh
set -eu
printf "environment: local\n" >"$PROCTOR_INSTANCE_DIR/binding.yaml"
