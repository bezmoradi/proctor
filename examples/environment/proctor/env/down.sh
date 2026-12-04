#!/bin/sh
set -eu
. "${PROCTOR_KIT_DIR:?run this from proctor run, or see examples/environment/README.md}/proctor-env.sh"

proctor_stop_all
