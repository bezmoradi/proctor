#!/bin/sh
set -eu
cp "proctor/environments/selfcheck/drivers-totp-seeded/environments/${SELFCHECK_BINDING:-local}.yaml" "$PROCTOR_INSTANCE_DIR/binding.yaml"
cp proctor/environments/selfcheck/drivers-totp-seeded/environments/vars.env "$PROCTOR_ENV_FILE"
