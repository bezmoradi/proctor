#!/bin/sh
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/reported-runs/gone.sh

closes 'env up' hang-up env up
leaves 'the reader of env up leaves' true env up
proctor env status | grep -v '^Checkout:' | sed 's/^/  /'
leaves 'the reader of env up --json leaves' true env up --json
proctor env status | grep -v '^Checkout:' | sed 's/^/  /'
