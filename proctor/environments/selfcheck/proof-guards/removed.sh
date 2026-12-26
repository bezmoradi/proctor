#!/bin/sh
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/proof-guards/lib.sh
base
edited file-and-entry
rm proctor/proofs/dates.yaml
manifest money
listed
edited file-only
rm proctor/proofs/dates.yaml
listed
edited entry-only
manifest money
listed
edited whole-list
manifest
listed
edited one-proof
change money.yaml '/FEE-001/,$d'
listed
edited configuration-and-all
rm -r proctor/proctor.yaml proctor/manifest.yaml proctor/proofs
listed | grep proof
