#!/bin/sh
cd "$(dirname -- "$0")/.." || exit 2
golangci=v2.14.0
markdownlint=docker.io/davidanson/markdownlint-cli2:v0.25.0@sha256:b08223e17462fa15145e5ec429cd965cda4f9bc006ead6cd4dacc7de1a4edb06
ruff=ghcr.io/astral-sh/ruff:0.17.8@sha256:49a800f3cfca89f992186078528dc5b8d331c25256b215b598dabcaa982f98fb
actionlint=docker.io/rhysd/actionlint:1.7.12@sha256:b1934ee5f1c509618f2508e6eb47ee0d3520686341fec936f3b79331f9315667
zizmor=ghcr.io/zizmorcore/zizmor:1.33.1@sha256:ecd3ffe6158de1322e05a044ed43749bee12b1dccb7e1a7859bc6ac4b2a1c516
shellcheck=docker.io/koalaman/shellcheck:v0.12.0@sha256:58f379f5dc85dd049c9795f66706745f7cf9c8638f5149f4a5b87c0d42de4149
lychee=docker.io/lycheeverse/lychee:0.24.2@sha256:e2d19e57cf6ab037026f20b8e449a1f30d9d7f81eef4194763aab2eab20bd28d
typos=1.52.0
gitleaks=8.30.1
root=$(pwd)
tmp=$(mktemp -d "${TMPDIR:-/tmp}/lint.XXXXXX") || exit 2
trap 'rm -rf "$tmp"' EXIT
trap 'exit 1' HUP INT TERM

tracked() {
	git ls-files -z --cached --others --exclude-standard -- "$@" >"$tmp/files" || exit 1
	[ -s "$tmp/files" ] || {
		echo "lint: git lists no files for: $*"
		exit 1
	}
}

fetch() {
	curl -fsSL --retry 3 -o "$tmp/download.tar.gz" "$1" || exit 1
	if command -v sha256sum >/dev/null; then
		got=$(sha256sum "$tmp/download.tar.gz")
	else
		got=$(shasum -a 256 "$tmp/download.tar.gz")
	fi
	if [ "${got%% *}" != "$2" ]; then
		echo "lint: $1 has SHA-256 ${got%% *}, not $2"
		exit 1
	fi
	tar -xzf "$tmp/download.tar.gz" -C "$tmp" "$3" || exit 1
}

unknown_platform() {
	echo "lint: $1 has no pinned download for $platform"
	exit 1
}

platform=$(uname -s)/$(uname -m)
case ${1:-} in
go)
	failed=
	modules=$(git ls-files --cached --others --exclude-standard -- go.mod '*/go.mod' | sed 's,/*go\.mod$,,; s,^$,.,') || exit 2
	[ -n "$modules" ] || {
		echo "lint: git lists no go.mod, so there is no module to check"
		exit 2
	}
	GOBIN="$tmp" go install "github.com/golangci/golangci-lint/v2/cmd/golangci-lint@$golangci" || exit 1
	for m in $modules; do
		for os in linux darwin; do
			echo "golangci-lint: $m for $os"
			(cd "$m" && GOOS=$os CGO_ENABLED=0 GOWORK=off "$tmp/golangci-lint" run --config "$root/.golangci.yml" ./...) || failed="$failed $m($os)"
		done
	done
	if [ -n "$failed" ]; then
		echo "lint: golangci-lint failed in:$failed"
		exit 1
	fi
	;;
markdown)
	tracked '*.md'
	xargs -0 docker run --rm --network none -v "$root:/workdir:ro" -w /workdir "$markdownlint" <"$tmp/files"
	;;
python)
	tracked '*.py'
	xargs -0 docker run --rm --network none -v "$root:/mnt:ro" -w /mnt "$ruff" check --isolated --no-cache --select F <"$tmp/files"
	;;
shell)
	tracked '*.sh' '.githooks/*'
	xargs -0 docker run --rm --network none -v "$root:/mnt:ro" -w /mnt "$shellcheck" --norc -S warning <"$tmp/files"
	;;
links)
	tracked '*.md'
	xargs -0 docker run --rm --network none -v "$root:/input:ro" -w /input "$lychee" --config /dev/null --offline --include-fragments --no-progress <"$tmp/files"
	;;
spelling)
	case $platform in
	Linux/x86_64) set -- x86_64-unknown-linux-musl 6155d4114f9a0f5b8f6d4fda96266c9d5f6add71df80da7f684ee5e72eb14588 ;;
	Linux/aarch64) set -- aarch64-unknown-linux-musl 63b7d4478d467a61fe47cdb3162f720c6797856e61a04f7e125d1cdc282488b8 ;;
	Darwin/x86_64) set -- x86_64-apple-darwin 8de057f425909b02c0184892539755d70ecc3244c4b214ae9382cedd691127e0 ;;
	Darwin/arm64) set -- aarch64-apple-darwin 90724dd2905cb1ce033343c71ed60e52fe898674f882803e3110cd228e09e1c5 ;;
	*) unknown_platform typos ;;
	esac
	fetch "https://github.com/crate-ci/typos/releases/download/v$typos/typos-v$typos-$1.tar.gz" "$2" ./typos
	tracked
	xargs -0 "$tmp/typos" --isolated --config .typos.toml <"$tmp/files"
	;;
secrets)
	case $platform in
	Linux/x86_64) set -- linux_x64 551f6fc83ea457d62a0d98237cbad105af8d557003051f41f3e7ca7b3f2470eb ;;
	Linux/aarch64) set -- linux_arm64 e4a487ee7ccd7d3a7f7ec08657610aa3606637dab924210b3aee62570fb4b080 ;;
	Darwin/x86_64) set -- darwin_x64 dfe101a4db2255fc85120ac7f3d25e4342c3c20cf749f2c20a18081af1952709 ;;
	Darwin/arm64) set -- darwin_arm64 b40ab0ae55c505963e365f271a8d3846efbc170aa17f2607f13df610a9aeb6a5 ;;
	*) unknown_platform gitleaks ;;
	esac
	if [ "$(git rev-parse --is-shallow-repository)" != false ]; then
		echo "lint: this clone doesn't hold the whole history, so its secrets can't be looked for; run git fetch --unshallow"
		exit 1
	fi
	fetch "https://github.com/gitleaks/gitleaks/releases/download/v$gitleaks/gitleaks_${gitleaks}_$1.tar.gz" "$2" gitleaks
	"$tmp/gitleaks" git --config .gitleaks.toml --log-opts="--full-history -m --diff-filter=tuxdb HEAD" --ignore-gitleaks-allow --redact --no-banner --verbose .
	;;
tests)
	find . \( -name '*_test.go' -o -name testdata \) -not -path './.git/*' -not -path './.worktrees/*' >"$tmp/found" || exit 1
	if [ -s "$tmp/found" ]; then
		cat "$tmp/found"
		echo "lint: AGENTS.md allows no *_test.go files and no testdata"
		exit 1
	fi
	;;
actionlint)
	docker run --rm --network none -v "$root:/repo:ro" -w /repo "$actionlint"
	;;
zizmor)
	docker run --rm -e GH_TOKEN -v "$root:/repo:ro" -w /repo "$zizmor" --strict-collection --collect=all --no-progress --color never .github actions
	;;
reference-workflows)
	for f in proctor.yml proctor-cli.yml; do
		sed 's/@<commit>$/@0000000000000000000000000000000000000000/' "examples/github/$f" >"$tmp/$f" || exit 1
	done
	chmod 755 "$tmp"
	docker run --rm --network none -v "$tmp:/repo:ro" -w /repo "$actionlint" proctor.yml proctor-cli.yml || failed=1
	docker run --rm --network none -v "$tmp:/repo:ro" -w /repo "$zizmor" --offline --collect=all --no-progress --color never proctor.yml proctor-cli.yml || failed=1
	[ -z "${failed:-}" ]
	;;
*)
	echo "usage: scripts/lint.sh go|markdown|python|shell|links|spelling|secrets|tests|actionlint|zizmor|reference-workflows" >&2
	exit 2
	;;
esac
