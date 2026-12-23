#!/bin/sh
set -e
cd "$(dirname -- "$0")/.."
git status --porcelain --untracked-files=all
list=$(mktemp "${TMPDIR:-/tmp}/tree-state.XXXXXX")
trap 'rm -f "$list"' EXIT
git ls-files -z --cached --others --exclude-standard >"$list"
xargs -0 cksum <"$list" 2>&1 || true
