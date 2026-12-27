#!/bin/sh
cd "$(dirname -- "$0")/.." || exit 2
govulncheck=v1.9.0
failed=
modules=$(git ls-files --cached --others --exclude-standard -- go.mod '*/go.mod' | sed 's,/*go\.mod$,,; s,^$,.,') || exit 2
[ -n "$modules" ] || {
	echo "check-go: git lists no go.mod, so there is no module to check"
	exit 2
}

report() {
	if [ -n "$failed" ]; then
		echo "check-go: $1:$failed"
		exit 1
	fi
}

cross_build() {
	missed=
	for m in $modules; do
		echo "cross-build: $1 $m"
		(cd "$m" && export GOOS="${1%/*}" GOARCH="${1#*/}" CGO_ENABLED=0 GOWORK=off && go build -o /dev/null ./... && go vet ./...) || missed="$missed $m"
	done
	if [ -n "$missed" ]; then
		echo "cross-build: $1 failed in:$missed"
	else
		echo "cross-build: $1 passed"
	fi
}

case ${1:-} in
modules)
	tmp=$(mktemp -d "${TMPDIR:-/tmp}/check-go.XXXXXX") || exit 1
	trap 'rm -rf "$tmp"' EXIT
	trap 'exit 1' HUP INT TERM
	go build ./... || failed="$failed go-build"
	go vet ./... || failed="$failed go-vet"
	find . -path ./.worktrees -prune -o -type f -name '*.go' -print0 >"$tmp/written" || failed="$failed find"
	unformatted=$(xargs -0 gofmt -l <"$tmp/written") || failed="$failed gofmt"
	if [ -n "$unformatted" ]; then
		printf '%s\n' "$unformatted"
		echo "check-go: gofmt would change these files; run gofmt -w on them"
		failed="$failed format"
	fi
	for m in $modules; do
		(
			cd "$m" && export GOWORK=off || exit 1
			missed=
			for os in linux darwin; do
				GOOS=$os CGO_ENABLED=0 go list -f '{{.Dir}}' ./... >>"$tmp/listed" || missed=1
			done
			go vet ./... || missed=1
			go build -o /dev/null ./... || missed=1
			go mod tidy -diff || missed=1
			outdated=$(go fix -diff ./...) || missed=1
			if [ -n "$outdated" ]; then
				printf '%s\n' "$outdated"
				echo "check-go: go fix would change $m as above; run go fix ./... in it"
				missed=1
			fi
			[ -z "$missed" ]
		) || failed="$failed $m"
	done
	git ls-files --cached --others --exclude-standard -- '*.go' >"$tmp/tracked" || exit 1
	while IFS= read -r file; do
		[ ! -f "$file" ] || printf '%s\n' "$file"
	done <"$tmp/tracked" >"$tmp/files"
	root=$(pwd) awk '{ sub("/?[^/]*$", ""); print ENVIRON["root"] ($0 == "" ? "" : "/" $0) }' "$tmp/files" | sort -u >"$tmp/folders"
	sort -u "$tmp/listed" | comm -13 - "$tmp/folders" >"$tmp/skipped"
	if [ -s "$tmp/skipped" ]; then
		cat "$tmp/skipped"
		echo "check-go: ./... leaves these folders out for this machine's processor on Linux and macOS, so golangci-lint doesn't read their Go code; look for a go.mod line that ignores them, a folder name that starts with _ or ., or a build tag or file name that limits them to another system or processor"
		failed="$failed skipped-folders"
	fi
	report "these failed, a module being vetted, built and compared with go mod tidy and go fix with GOWORK=off"
	;;
cross)
	tmp=$(mktemp -d "${TMPDIR:-/tmp}/cross.XXXXXX") || exit 1
	trap 'rm -rf "$tmp"' EXIT
	trap 'exit 1' HUP INT TERM
	for t in linux/amd64 linux/arm64 darwin/amd64 darwin/arm64; do
		cross_build "$t" >"$tmp/${t%/*}-${t#*/}" 2>&1 &
	done
	wait
	for t in linux/amd64 linux/arm64 darwin/amd64 darwin/arm64; do
		log=$tmp/${t%/*}-${t#*/}
		cat "$log"
		[ "$(tail -n 1 "$log")" = "cross-build: $t passed" ] || failed="$failed $t"
	done
	report "cross-builds failed for"
	;;
vulnerabilities)
	for m in $modules; do
		echo "govulncheck: $m"
		(cd "$m" && GOWORK=off go run "golang.org/x/vuln/cmd/govulncheck@$govulncheck" ./...) || failed="$failed $m"
	done
	report "govulncheck found vulnerabilities the code reaches, or couldn't run, in"
	;;
*)
	echo "usage: scripts/check-go.sh modules|cross|vulnerabilities" >&2
	exit 2
	;;
esac
