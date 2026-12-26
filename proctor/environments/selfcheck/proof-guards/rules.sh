#!/bin/sh
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/proof-guards/lib.sh
base
edited ensures-removed
change money.yaml 's/, "result >= spent"//'
listed
edited ensures-changed
change money.yaml 's/result <= limit/result <= limit + 1/'
listed
edited ensures-changed-in-spacing
change dates.yaml 's/result <= 31/result<=31/'
listed
edited ensures-replaced-by-more
change dates.yaml 's/"result <= 31"/"result <= 32", "result >= 28"/'
listed
edited ensures-moved-to-requires
change dates.yaml 's/ensures: \["result <= 31"\]/requires: ["month <= 12"]\n    ensures: ["true"]/'
listed
