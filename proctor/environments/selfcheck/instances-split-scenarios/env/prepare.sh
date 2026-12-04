#!/bin/sh
set -eu
printf prepared > "$PROCTOR_SHARED_DIR/stamp.new"
mv "$PROCTOR_SHARED_DIR/stamp.new" "$PROCTOR_SHARED_DIR/stamp"
