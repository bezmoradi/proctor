#!/bin/sh
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/proof-guards/lib.sh
base
edited requires-added
change dates.yaml 's/^    ensures/    requires: ["month >= 1"]\n    ensures/'
listed
edited requires-changed
change money.yaml 's/spent >= 0/spent > 0/'
listed
edited requires-replaced-by-more
change money.yaml 's/"spent >= 0"/"spent >= 1", "limit < 100"/'
listed
edited function
change money.yaml 's/billing.Charge/billing.ChargeSafely/'
listed
