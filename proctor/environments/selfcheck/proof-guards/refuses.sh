#!/bin/sh
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/proof-guards/lib.sh
base
edited added
printf '    refuses: ["result == 45", "result == 99"]\n' >>proctor/proofs/dates.yaml
listed
cp proctor/proofs/dates.yaml "$base/proctor/proofs/dates.yaml"
edited in-another-order
change dates.yaml 's/"result == 45", "result == 99"/"result == 99", "result == 45"/'
listed
edited one-removed
change dates.yaml 's/"result == 45", //'
listed
edited one-changed
change dates.yaml 's/result == 45/result == 46/'
listed
edited all-removed
change dates.yaml '/refuses/d'
listed
edited another-id
change dates.yaml 's/DAY-001/DAYS-1/'
listed
edited another-id-and-entry
change dates.yaml -e 's/DAY-001/DAYS-1/' -e 's/result == 45/result == 46/'
listed
