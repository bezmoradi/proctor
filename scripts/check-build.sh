#!/bin/sh
cd "$(dirname -- "$0")/.." || exit 1
tmp=$(mktemp -d "${TMPDIR:-/tmp}/check-build.XXXXXX") || exit 1
trap 'rm -rf "$tmp"' EXIT
git status --porcelain --untracked-files=all >"$tmp/before" || exit 1
scripts/build.sh "$tmp/bin" || exit 1
"$tmp/bin/proctor" version || exit 1
"$tmp/bin/proctor" version --features || exit 1
sh scripts/check-docs.sh "$tmp/bin/proctor" || exit 1
git status --porcelain --untracked-files=all >"$tmp/after" || exit 1
if ! diff "$tmp/before" "$tmp/after"; then
	echo "check-build: scripts/build.sh changed or added files in the checkout"
	exit 1
fi
