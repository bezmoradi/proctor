#!/bin/sh
here=$(pwd)
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/review/lib.sh
python3 -B "$here/proctor/environments/selfcheck/review/refusals.py" "$(dirname "$(command -v proctor)")/proctor-sim" "$TMPDIR" 2>&1
