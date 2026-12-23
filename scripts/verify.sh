#!/bin/sh
cd "$(dirname -- "$0")/.." || exit 2
[ $# = 0 ] || {
	echo "usage: scripts/verify.sh" >&2
	exit 2
}
commit=$(git rev-parse HEAD) || exit 2
tmp=$(mktemp -d "${TMPDIR:-/tmp}/verify.XXXXXX") || exit 2
mkdir "$tmp/bin" "$tmp/out" || exit 2
git status --porcelain --untracked-files=all >"$tmp/before" || exit 2
started=

stop_examples() {
	for stack in $started; do
		docker compose -f "examples/$stack/compose.yaml" down -v --rmi local
	done
	started=
}
trap 'stop_examples >/dev/null 2>&1; rm -rf "$tmp"' EXIT
trap 'echo "verify: interrupted"; exit 1' HUP INT TERM

docker=
docker info >/dev/null 2>&1 || docker="Docker isn't running or isn't installed"
jq=
command -v jq >/dev/null || jq="jq isn't installed"
clean=
[ ! -s "$tmp/before" ] || clean="the checkout has uncommitted changes, and a verdict is about a commit"
built="the build failed"

not_run() {
	echo "NOT RUN  $1: $2" | tee -a "$tmp/results"
}

check() {
	name=$1 blocked=$2
	shift 2
	if [ -n "$blocked" ]; then
		not_run "$name" "$blocked"
		return 1
	fi
	echo "running  $name"
	began=$(date +%s)
	if "$@" >"$tmp/log" 2>&1 </dev/null; then
		echo "PASS     $name ($(($(date +%s) - began))s)" | tee -a "$tmp/results"
		return 0
	fi
	cat "$tmp/log"
	echo "FAIL     $name: $*" | tee -a "$tmp/results"
	return 1
}

same_tree() {
	git status --porcelain --untracked-files=all >"$tmp/after" && diff "$tmp/before" "$tmp/after"
}

echo "verify: checking $commit"
[ -z "$clean" ] || echo "verify: with uncommitted changes"

check "No comments" "" go run ./scripts/nocomments
check "No tests" "" sh scripts/lint.sh tests
check "Files" "" sh scripts/check-files.sh
check "Spelling" "" sh scripts/lint.sh spelling
check "Required checks" "" go run ./scripts/checkrequired
check "actionlint" "$docker" sh scripts/lint.sh actionlint
check "zizmor" "$docker" sh scripts/lint.sh zizmor
check "Reference workflows" "$docker" sh scripts/lint.sh reference-workflows
check "Shell" "$docker" sh scripts/lint.sh shell
check "Python" "$docker" sh scripts/lint.sh python
check "Markdown" "$docker" sh scripts/lint.sh markdown
check "Links" "$docker" sh scripts/lint.sh links
check "Secrets" "" sh scripts/lint.sh secrets
check "Go modules" "" sh scripts/check-go.sh modules
check "Lint" "" sh scripts/lint.sh go
check "Architecture" "" sh scripts/check-arch.sh
check "Build" "" sh scripts/check-build.sh
check "Cross-builds" "" sh scripts/check-go.sh cross
check "Vulnerabilities" "" sh scripts/check-go.sh vulnerabilities
check "Programs for the examples" "" scripts/build.sh "$tmp/bin" && built=

example() {
	name=$1 blocked=$2
	shift 2
	check "$name" "${built:-$blocked}" sh scripts/check-examples.sh "$1" "$tmp/bin" "$tmp/out"
}

example "proctor init" "" init
example "Self-check, in local mode" "" self
started=sample
example "Sample" "$docker" sample
example "Python example driver" "${docker:-$jq}" python
[ -n "$docker" ] || stop_examples
example "Environment example" "$docker" environment
example "Environment example leaves nothing running" "$docker" environment-left
started=drivers
example "Drivers" "${docker:-$jq}" drivers
example "Drivers' failures" "${docker:-$jq}" failures
example "Drivers' refused proofs" "${docker:-$jq}" refused
[ -n "$docker" ] || stop_examples
image="the reference application's image wasn't built"
check "Reference workflow, build" "$docker" docker build -t app:tested examples/github && image=
example "Reference workflow, sandbox" "$image" sandbox
example "Reference workflow, verify" "$image" github
check "Reference workflow, verdict" "${built:-${image:-$clean}}" "$tmp/bin/proctor" report verdict "$tmp/out/reference-report.json" --mode local --commit "$commit"
[ -n "$image" ] || docker image rm app:tested proctor-verify-app:tested >/dev/null 2>&1
check "The checkout is as it was" "" same_tree

echo
echo "verify: $commit$([ -z "$clean" ] || echo ", with uncommitted changes")"
cat "$tmp/results"
echo "Only GitHub can run: approval, verify and verdict of the authoritative Self-check, claude-review, Linked issue, Breaking label, Workflow guard, zizmor's online audits unless GH_TOKEN is set, and a release's attestations. A merge still waits for them."
if grep -qv '^PASS ' "$tmp/results"; then
	echo "verify: not everything passed"
	exit 1
fi
echo "verify: everything this machine can check passed"
