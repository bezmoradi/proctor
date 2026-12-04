#!/bin/sh
set -eu
. "${PROCTOR_KIT_DIR:?run this from proctor run or proctor env up}/proctor-env.sh"

proctor_stop_all
