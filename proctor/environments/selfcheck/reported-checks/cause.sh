#!/bin/sh
here=$(pwd)
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/review/lib.sh
repo cause
at=proctor/environments/selfcheck/run
rm -rf proctor
mkdir -p "$at"
cp -R "$here/$at/." "$at/"
commit failing
proctor run --no-progress -c "$at/proctor.yaml" --only R-002
echo "run: exit $?"
proctor run --no-progress -c "$at/proctor.yaml" --only R-002 --brief
echo "brief: exit $?"
