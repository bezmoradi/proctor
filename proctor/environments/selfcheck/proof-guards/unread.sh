#!/bin/sh
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/proof-guards/lib.sh
base
edited head-file
change money.yaml 's/ensures:/ensure:/'
listed
edited head-file-and-entry-gone
change money.yaml 's/ensures:/ensure:/'
manifest dates
listed
edited head-manifest
echo 'proof: []' >>proctor/manifest.yaml
listed
edited same-id
change dates.yaml 's/DAY-001/FEE-001/'
listed
cp -R "$base" "$tmp/whole"
rm -rf "$head" && cp -R "$base" "$head"
cd "$base" || exit 9
change money.yaml 's/ensures:/ensure:/'
echo "== base-file"
listed
echo "== both-files-the-same"
cp proctor/proofs/money.yaml "$head/proctor/proofs/money.yaml"
listed
echo "== base-file-and-entry-gone"
(cd "$head" && manifest dates)
listed
rm -rf "$base" && cp -R "$tmp/whole" "$base" && cd "$base" || exit 9
echo 'proof: []' >>proctor/manifest.yaml
edited base-manifest
rm -r proctor/proofs
manifest
listed
cd "$base" || exit 9
rm -r proctor/proofs
echo 'proofs: [' >>proctor/manifest.yaml
echo "== base-manifest-not-yaml"
listed
