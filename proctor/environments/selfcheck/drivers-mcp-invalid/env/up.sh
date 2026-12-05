#!/bin/sh
set -eu
cp "proctor/environments/selfcheck/drivers-mcp-invalid/environments/remote.yaml" "$PROCTOR_INSTANCE_DIR/binding.yaml"
