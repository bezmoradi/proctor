#!/bin/sh
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/prove-report/lib.sh
project verdicts
four_verdicts
commit proofs
document
