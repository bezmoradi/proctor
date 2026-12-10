#!/bin/sh
set -eu
left=$((3600 - $(date +%s) % 3600))
if [ "$left" -lt 15 ]; then
	sleep "$((left + 1))"
fi
cp "proctor/environments/selfcheck/drivers-totp/environments/local.yaml" "$PROCTOR_INSTANCE_DIR/binding.yaml"
