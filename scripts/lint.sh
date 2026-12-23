#!/bin/sh
cd "$(dirname -- "$0")/.." || exit 2
golangci=v2.14.0
markdownlint=docker.io/davidanson/markdownlint-cli2:v0.18.1@sha256:173cb697a255a8a985f2c6a83b4f7a8b3c98f4fb382c71c45f1c52e4d4fed63a
ruff=ghcr.io/astral-sh/ruff:0.14.10@sha256:4fa40e7ecb76ed74dc4e6715dc38cd14609a990f0dbbe9ba0b6d1385006a5c81
root=$(pwd)

case ${1:-} in
go)
	failed=
	for m in . protocol drivers/* simulators examples/sample; do
		echo "golangci-lint: $m"
		(cd "$m" && GOWORK=off go run "github.com/golangci/golangci-lint/v2/cmd/golangci-lint@$golangci" run --config "$root/.golangci.yml" ./...) || failed="$failed $m"
	done
	if [ -n "$failed" ]; then
		echo "lint: golangci-lint failed in:$failed"
		exit 1
	fi
	;;
markdown)
	git ls-files -z '*.md' | xargs -0 docker run --rm --network none -v "$root:/workdir:ro" -w /workdir "$markdownlint"
	;;
python)
	git ls-files -z '*.py' | xargs -0 docker run --rm --network none -v "$root:/mnt:ro" -w /mnt "$ruff" check --isolated --no-cache --select F
	;;
*)
	echo "usage: scripts/lint.sh go|markdown|python" >&2
	exit 2
	;;
esac
