#!/bin/sh
cd "$(dirname -- "$0")/.." || exit 2
govulncheck=v1.9.0
failed=

report() {
	if [ -n "$failed" ]; then
		echo "check-go: $1:$failed"
		exit 1
	fi
}

case ${1:-} in
modules)
	go build ./... || failed="$failed go-build"
	go vet ./... || failed="$failed go-vet"
	unformatted=$(gofmt -l .) || failed="$failed gofmt"
	if [ -n "$unformatted" ]; then
		printf '%s\n' "$unformatted"
		echo "check-go: gofmt would change these files; run gofmt -w on them"
		failed="$failed format"
	fi
	for m in protocol drivers/* simulators examples/sample; do
		(cd "$m" && GOWORK=off go vet ./... && GOWORK=off go build -o /dev/null ./...) || failed="$failed $m"
	done
	report "these failed, a module being vetted and built with GOWORK=off"
	;;
cross)
	for t in linux/amd64 linux/arm64 darwin/amd64 darwin/arm64; do
		for m in . protocol drivers/* simulators examples/sample; do
			echo "cross-build: $t $m"
			(cd "$m" && export GOOS="${t%/*}" GOARCH="${t#*/}" CGO_ENABLED=0 GOWORK=off && go build -o /dev/null ./... && go vet ./...) || failed="$failed $t:$m"
		done
	done
	report "cross-builds failed for"
	;;
vulnerabilities)
	for m in . protocol drivers/* simulators examples/sample; do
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
