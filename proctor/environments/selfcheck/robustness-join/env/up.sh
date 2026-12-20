#!/bin/sh
set -eu
printf 'environment: selfcheck\n' >"$PROCTOR_INSTANCE_DIR/binding.yaml"
