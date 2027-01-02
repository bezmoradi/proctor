#!/bin/sh
tmp=$(mktemp -d) || exit 9
unread=$PWD/proctor/environments/selfcheck/reported-runs/unread.py
. proctor/environments/selfcheck/reported-runs/lib.sh
export HOME=$tmp/home
mkdir "$HOME"
repo unread
config
passing
commit base
proctor run --no-progress --report "$tmp/run.json" >/dev/null 2>&1
echo "run: exit $?"
proctor env up >/dev/null 2>&1
echo "env up: exit $?"

without() {
	python3 -I "$unread" proctor "$@" >"$tmp/said"
	code=$(head -n 1 "$tmp/said")
	grep -q '^  proctor: writing the output: .*broken pipe$' "$tmp/said" && code="$code, and says so"
	echo "$* without a reader: $code" | sed "s#$tmp#TMP#g"
}

without env status
without env status --json
without env down --json
proctor env status | grep -v '^Checkout:'
without diff --base HEAD --working-tree
without diff --base HEAD --working-tree --json
without report show A-1 "$tmp/run.json"
without report verdict "$tmp/run.json"
without version
without version --json
without --help
without help run
without run --help
without completion bash
