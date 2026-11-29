#!/bin/sh
set -eu
rm -rf "/tmp/diffmut-mutate-$PROCTOR_INSTANCE_NAME"
[ "$PROCTOR_MUTANT" != M-06 ]
