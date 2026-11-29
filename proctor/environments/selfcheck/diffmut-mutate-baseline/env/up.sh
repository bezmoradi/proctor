#!/bin/sh
set -eu
d="/tmp/diffmut-baseline-$PROCTOR_INSTANCE_NAME"
mkdir -p "$d"
printf 'environment: diffmut-baseline\n' > "$d/binding.yaml"
