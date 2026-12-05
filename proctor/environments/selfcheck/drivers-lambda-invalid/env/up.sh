#!/bin/sh
set -eu
cp "proctor/environments/selfcheck/drivers-lambda-invalid/environments/aws.yaml" "$PROCTOR_INSTANCE_DIR/binding.yaml"
