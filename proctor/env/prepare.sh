#!/bin/sh
set -eu
[ -z "${PROCTOR_SELF_SANDBOX:-}" ] || exit 0
cd "$PROCTOR_SHARED_DIR"
GOCACHE=$PROCTOR_SHARED_DIR/go-build go build std
