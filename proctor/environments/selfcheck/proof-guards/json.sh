#!/bin/sh
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/proof-guards/lib.sh
base
edited json >"$tmp/title"
change dates.yaml -e 's/<= 31/<= 32/' -e 's/has no more than 31 days/is short/'
proctor diff --json --base-dir "$base" --head-dir "$head"
