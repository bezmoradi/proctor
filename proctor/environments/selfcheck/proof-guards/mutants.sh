#!/bin/sh
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/proof-guards/lib.sh
base
edited added
cat >>proctor/proofs/dates.yaml <<'Y'
    mutants:
      - { id: LONG, title: a month of 32 days, edits: [{ file: internal/dates/days.go, find: "31", replace: "32" }] }
      - { id: LEAP, title: no leap year, edits: [{ file: internal/dates/days.go, find: "return 29", replace: "return 28" }] }
Y
listed
cp proctor/proofs/dates.yaml "$base/proctor/proofs/dates.yaml"
edited one-removed
change dates.yaml '/id: LONG/d'
listed
edited one-changed
change dates.yaml 's/return 28/return 30/'
listed
edited another-title
change dates.yaml 's/no leap year/every year is common/'
listed
edited all-removed
change dates.yaml '/mutants:/,$d'
listed
edited another-proof-id
change dates.yaml 's/DAY-001/DAYS-1/'
listed
edited another-proof-id-and-mutant
change dates.yaml -e 's/DAY-001/DAYS-1/' -e '/id: LEAP/d'
listed
edited another-killed-by
change dates.yaml 's/title: a month/killed_by: ["result <= 31"], &/'
listed
