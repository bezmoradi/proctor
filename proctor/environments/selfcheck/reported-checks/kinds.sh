#!/bin/sh
tmp=$(mktemp -d) || exit 9
here=$(pwd)
bin=$(dirname "$(command -v proctor)")
. proctor/environments/selfcheck/review/lib.sh
repo kinds
python3 -B "$here/proctor/environments/selfcheck/reported-checks/kinds.py" "$bin" "$here/drivers"
