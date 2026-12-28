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
edited now-harmless
change dates.yaml 's/id: LONG/&, harmless: true/'
listed
rm -rf "$base" && cp -R "$head" "$base"
edited no-longer-harmless
change dates.yaml 's/, harmless: true//'
listed
edited the-harmless-edit-removed
change dates.yaml '/id: LONG/d'
listed
rm -rf "$base" && cp -R "$head" "$base"
edited a-harmless-edit-added
change dates.yaml 's/\(.*\)id: LEAP\(.*\)/&\
      - { id: SAME, harmless: true, title: a comment, edits: [{ file: internal\/dates\/days.go, find: "29", replace: "30 - 1" }] }/'
listed
