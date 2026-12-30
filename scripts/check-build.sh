#!/bin/sh
cd "$(dirname -- "$0")/.." || exit 1
[ $# -le 1 ] || {
	echo "usage: scripts/check-build.sh [folder for the built programs]" >&2
	exit 2
}
tmp=$(mktemp -d "${TMPDIR:-/tmp}/check-build.XXXXXX") || exit 1
trap 'rm -rf "$tmp"' EXIT
sh scripts/tree-state.sh >"$tmp/before" || exit 1
bin=${1:-$tmp/bin}
scripts/build.sh "$bin" || exit 1
"$bin/proctor" version || exit 1
"$bin/proctor" version --features || exit 1
sh scripts/check-docs.sh "$bin/proctor" || exit 1
sh scripts/tree-state.sh >"$tmp/after" || exit 1
if ! diff "$tmp/before" "$tmp/after"; then
	echo "check-build: scripts/build.sh changed or added files in the checkout"
	exit 1
fi
