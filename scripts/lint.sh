#!/bin/sh
cd "$(dirname -- "$0")/.." || exit 2
golangci=v2.14.0
markdownlint=docker.io/davidanson/markdownlint-cli2:v0.24.2@sha256:c768e94d8bb161c449bde28f60656929ca1f02c3010a405f65c9cac71563a889
ruff=ghcr.io/astral-sh/ruff:0.17.7@sha256:4f73d03f5f22c169f1f2231c6e57f2122e2cd3d7079d2dcd373dd56ee8601e99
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
