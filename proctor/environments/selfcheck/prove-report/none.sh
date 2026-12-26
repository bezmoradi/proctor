#!/bin/sh
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/prove-report/lib.sh
project none
printf 'specifications:\n  - { id: a, path: specs/a.yaml }\n' >proctor/manifest.yaml
rmdir proctor/proofs
document
