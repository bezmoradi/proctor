#!/bin/sh
cd "$(dirname -- "$0")/.." || exit 2
[ $# = 0 ] || {
	echo "usage: scripts/verify.sh" >&2
	exit 2
}
commit=$(git rev-parse HEAD) || exit 2
tmp=$(mktemp -d "${TMPDIR:-/tmp}/verify.XXXXXX") || exit 2
mkdir "$tmp/bin" "$tmp/out" || exit 2
sh scripts/tree-state.sh >"$tmp/before" || exit 2
changed=$(git status --porcelain --untracked-files=all) || exit 2
started=
missed=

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
[ -z "$changed" ] || clean="the checkout has uncommitted changes, and this check reads commits"
built="the build failed"

not_run() {
	missed=1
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
	missed=1
	cat "$tmp/log"
	echo "FAIL     $name: $*" | tee -a "$tmp/results"
	return 1
}

same_tree() {
	sh scripts/tree-state.sh >"$tmp/after" && diff "$tmp/before" "$tmp/after"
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
check "Secrets" "$clean" sh scripts/lint.sh secrets
check "Go modules" "" sh scripts/check-go.sh modules
check "Lint" "" sh scripts/lint.sh go
check "Architecture" "" sh scripts/check-arch.sh
check "Build" "" sh scripts/check-build.sh "$tmp/bin"
check "Data races" "$clean" go run -C scripts/measure . race
check "Cross-builds" "" sh scripts/check-go.sh cross
archives="the release archives weren't built"
check "Release archives" "$clean" scripts/release.sh 0.0.0-rehearsal "$tmp/dist" && archives=
check "Release archives' contents" "$archives" scripts/check-release.sh 0.0.0-rehearsal "$tmp/dist"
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
example "Python functions, proven" "$jq" language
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
echo "Only GitHub can run: approval, verify and verdict of the authoritative Self-check, the Claude review, Linked issue, Breaking label, Workflow guard, zizmor's online audits unless GH_TOKEN is set, and a release's attestations. A merge still waits for its required checks, all of these but the Claude review and the attestations."
if [ -n "$missed" ]; then
	echo "verify: not everything passed"
	exit 1
fi
echo "verify: everything this machine can check passed"
