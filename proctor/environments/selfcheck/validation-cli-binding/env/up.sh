#!/bin/sh
set -eu
cp "proctor/environments/selfcheck/validation-cli-binding/environments/${SELFCHECK_BINDING:-local}.yaml" "$PROCTOR_INSTANCE_DIR/binding.yaml"
