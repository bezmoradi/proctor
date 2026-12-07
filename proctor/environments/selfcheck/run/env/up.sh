#!/bin/sh
set -eu
binding=proctor/environments/selfcheck/run/environments/local.yaml
if [ -n "${SELFCHECK_AUTH_BINDING:-}" ]; then
	binding=$PROCTOR_CHECKOUT/proctor/environments/selfcheck/$SELFCHECK_AUTH_BINDING
fi
cp "$binding" "$PROCTOR_INSTANCE_DIR/binding.yaml"
