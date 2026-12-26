#!/bin/sh
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/proof-guards/lib.sh
base
edited nothing
listed
edited stronger
change money.yaml -e 's/"spent >= 0", //' -e 's/"result >= spent"/"result >= spent", "result >= 0"/'
listed
edited requires-all-dropped
change money.yaml '/requires/d'
listed
edited new-proof-and-file
printf 'proofs:\n  - { id: TAX-001, name: tax is never negative, function: internal/tax.Tax, requires: ["price >= 0", "rate >= 0"], ensures: ["result >= 0"] }\n' >proctor/proofs/tax.yaml
manifest money dates tax
listed
edited another-name
change dates.yaml 's/no more than 31/at most 31/'
listed
edited another-id
change dates.yaml 's/DAY-001/DAYS-1/'
listed
edited another-id-and-rule
change dates.yaml -e 's/DAY-001/DAYS-1/' -e 's/<= 31/<= 32/'
listed
edited another-path
mv proctor/proofs/dates.yaml proctor/proofs/days.yaml
manifest money days
listed
edited another-entry-id
sed 's/id: dates/id: days/' "$base/proctor/manifest.yaml" >proctor/manifest.yaml
listed
edited another-order
change money.yaml -e 's/"spent >= 0", "limit >= spent"/"limit >= spent", "spent >= 0"/' -e 's/"result <= limit", "result >= spent"/"result >= spent", "result <= limit"/'
manifest dates money
listed
edited loop-rules-added
printf '    loops: [{ loop: "for at < n", keeps: ["at >= 0"], decreases: n - at }]\n' >>proctor/proofs/dates.yaml
listed
cp proctor/proofs/dates.yaml "$base/proctor/proofs/dates.yaml"
edited loop-rules-changed
change dates.yaml -e 's/at >= 0/true/' -e 's/n - at/n/'
listed
edited loop-rules-removed
change dates.yaml '/loops/d'
listed
