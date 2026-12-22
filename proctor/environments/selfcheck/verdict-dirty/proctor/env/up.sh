#!/bin/sh
set -eu
[ ! -f .git/up ] || . ./.git/up
printf "environment: local\n" >"$PROCTOR_INSTANCE_DIR/binding.yaml"
