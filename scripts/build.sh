#!/usr/bin/env bash
[ -n "${BASH_VERSION:-}" ] || exec bash "$0" "$@"
set -euo pipefail

usage() {
	echo "usage: scripts/build.sh [--install] [--race LOG] [OUTDIR]" >&2
	echo "  OUTDIR defaults to bin in the repository; --install also copies the programs into \$(go env GOPATH)/bin" >&2
	echo "  --race builds proctor, its drivers and proctor-sim with Go's race detector, each writing what it finds to LOG.<pid>" >&2
	exit 2
}

install=0
race=""
out=""
while [ $# -gt 0 ]; do
	arg=$1
	shift
	case $arg in
	--install) install=1 ;;
	--race)
		race=${1:-}
		[[ $race == /* ]] && [[ $race != *[[:space:]]* ]] || {
			echo "build: --race needs an absolute path without spaces" >&2
			exit 2
		}
		shift
		;;
	-*) usage ;;
	*)
		[ -z "$out" ] || usage
		out=$arg
		;;
	esac
done
root=$(cd "$(dirname "$0")/.." && pwd)
out=${out:-$root/bin}
mkdir -p "$out"
out=$(cd "$out" && pwd)
cd "$root"

if command -v sha256sum >/dev/null 2>&1; then
	sum() { sha256sum "$@"; }
else
	sum() { shasum -a 256 "$@"; }
fi

drivers=""
for dir in "$root"/drivers/*/; do
	name=$(basename "$dir")
	[ -d "$dir/cmd/proctor-driver-$name" ] || continue
	if ! [[ $name =~ ^[a-z][a-z0-9_-]*$ ]]; then
		echo "build: drivers/$name: the name must match ^[a-z][a-z0-9_-]*\$" >&2
		exit 1
	fi
	if [ ! -f "$dir/go.mod" ]; then
		echo "build: drivers/$name has no go.mod; each one is its own module" >&2
		exit 1
	fi
	drivers="$drivers $name"
done
if [ -z "$drivers" ]; then
	echo "build: no drivers found under drivers/<name>/cmd/proctor-driver-<name>" >&2
	exit 1
fi

if git describe --tags >/dev/null 2>&1; then
	version=$(git describe --tags --always --dirty)
	version=${version#v}
elif desc=$(git describe --tags --always --dirty 2>/dev/null); then
	version=0.0.0-$desc
else
	version=""
fi

dirty_digest() {
	{
		git diff HEAD --binary --no-color --no-ext-diff --no-textconv
		git ls-files -z --others --exclude-standard | while IFS= read -r -d '' f; do
			if [ -L "$f" ]; then
				printf 'untracked link %s\0%s\0' "$f" "$(readlink "$f")"
			elif [ -f "$f" ]; then
				printf 'untracked file %s\0%s\0' "$f" "$(wc -c <"$f" | tr -d ' ')"
				cat "$f"
			else
				printf 'untracked other %s\0' "$f"
			fi
		done
	} | sum | cut -c1-12
}

if [ -n "$version" ] && [[ $version != *-dirty ]] && [ -n "$(git ls-files --others --exclude-standard | head -n 1)" ]; then
	version=$version-dirty
fi

case $version in
*-dirty)
	digest=$(dirty_digest)
	if ! [[ $digest =~ ^[0-9a-f]{12}$ ]]; then
		echo "build: couldn't hash the uncommitted changes for the version" >&2
		exit 1
	fi
	version=$version-$digest
	;;
esac

xflags() {
	[ -n "$version" ] || return 0
	local mod
	mod=$(GOWORK=off go list -m)
	echo "-X main.Version=$version -X $mod.Version=$version"
}

pins=$(mktemp -d "${TMPDIR:-/tmp}/proctor-build.XXXXXX")
trap 'rm -rf "$pins"' EXIT
json() {
	local text=${1//\\/\\\\}
	printf '"%s"' "${text//\"/\\\"}"
}
racelog=""
if [ -n "$race" ]; then
	racelog="-X main.raceLog=$race"
	cat >"$pins/race.go" <<'GO'
package main

import (
	"os"
	"syscall"
)

const raceOptions = "GORACE"

var raceLog string

func init() {
	if _, set := os.LookupEnv(raceOptions); set {
		if err := os.Unsetenv(raceOptions); err != nil {
			panic(err)
		}
		return
	}
	self, err := os.Executable()
	if err != nil {
		panic(err)
	}
	panic(syscall.Exec(self, os.Args, append(os.Environ(), raceOptions+"=atexit_sleep_ms=0 log_path="+raceLog)))
}
GO
fi
race_file() {
	printf '%s:%s' "$(json "$1/aa_race.go")" "$(json "$pins/race.go")"
}

build_module() {
	local dir=$1 prog=$2 extra=${3:-}
	[ -z "$race" ] || printf '{"Replace":{%s}}\n' "$(race_file "$root/$dir/cmd/$prog")" >"$pins/module.json"
	(
		cd "$root/$dir"
		GOWORK=off go build ${race:+-race -overlay "$pins/module.json"} -trimpath -buildvcs=false -ldflags "$(xflags) $extra $racelog" -o "$out/$prog" "./cmd/$prog"
	)
	echo "built $out/$prog"
}

(cd "$root/drivers/cli" && CGO_ENABLED=0 GOWORK=off go build -trimpath -buildvcs=false -o "$out/proctor-sandbox" ./cmd/proctor-sandbox)
echo "built $out/proctor-sandbox"
sandbox_sum=$(cd "$out" && sum proctor-sandbox | cut -d' ' -f1)

for d in $drivers; do
	extra=""
	[ "$d" != cli ] || extra="-X main.sandboxSHA256=$sandbox_sum"
	build_module "drivers/$d" "proctor-driver-$d" "$extra"
done
build_module simulators proctor-sim

CGO_ENABLED=0 GOWORK=off go build -trimpath -buildvcs=false -o "$out/proctor-spy" ./cmd/proctor-spy
echo "built $out/proctor-spy"
CGO_ENABLED=0 GOWORK=off go build -trimpath -buildvcs=false -o "$out/proctor-driver-golang" ./cmd/proctor-driver-golang
echo "built $out/proctor-driver-golang, only for the self-check"

linux_archs="amd64 arm64"
for arch in $linux_archs; do
	dest="$out/proctor-sims-linux-$arch"
	mkdir -p "$dest"
	chmod 0755 "$dest"
	(
		cd "$root/simulators"
		CGO_ENABLED=0 GOOS=linux GOARCH=$arch GOWORK=off go build -trimpath -buildvcs=false -ldflags "$(xflags)" -o "$dest/proctor-sim" ./cmd/proctor-sim
	)
	CGO_ENABLED=0 GOOS=linux GOARCH=$arch GOWORK=off go build -trimpath -buildvcs=false -o "$dest/proctor-spy" ./cmd/proctor-spy
	echo "built $dest/proctor-sim and proctor-spy"
done

sumfile="$pins/official.sum"
linuxsum="$pins/linux.sum"
coreflags=""
[ -z "$version" ] || coreflags="-X proctor/internal/commands.Version=$version"
for arch in $linux_archs; do
	(cd "$out/proctor-sims-linux-$arch" && for f in proctor-sim proctor-spy; do printf '%s  linux/%s/%s\n' "$(sum "$f" | cut -d' ' -f1)" "$arch" "$f"; done)
done > "$linuxsum"
(
	cd "$out"
	for d in $drivers; do
		sum "proctor-driver-$d"
	done
) > "$sumfile"
core_race=""
[ -z "$race" ] || core_race="$(race_file "$root/cmd/proctor"),"
printf '{"Replace":{%s%s:%s,%s:%s}}\n' "$core_race" "$(json "$root/internal/runner/official.sum")" "$(json "$sumfile")" "$(json "$root/internal/commands/linux.sum")" "$(json "$linuxsum")" > "$pins/overlay.json"
GOWORK=off go build -overlay "$pins/overlay.json" ${race:+-race} -trimpath -buildvcs=false -ldflags "$coreflags $racelog" -o "$out/proctor" ./cmd/proctor
echo "built $out/proctor ${version:-(no version from git)} with these pinned drivers:"
(cd "$out" && for d in $drivers; do sum "proctor-driver-$d"; done)

if [ "$install" -eq 1 ]; then
	gopath=$(go env GOPATH)
	dest="${gopath%%:*}/bin"
	mkdir -p "$dest"
	for f in proctor proctor-sandbox proctor-spy proctor-sim $(for d in $drivers; do echo "proctor-driver-$d"; done); do
		cp "$out/$f" "$dest/$f"
		echo "installed $dest/$f"
	done
	for arch in $linux_archs; do
		mkdir -p "$dest/proctor-sims-linux-$arch"
		chmod 0755 "$dest/proctor-sims-linux-$arch"
		for f in proctor-sim proctor-spy; do
			cp "$out/proctor-sims-linux-$arch/$f" "$dest/proctor-sims-linux-$arch/$f"
		done
		echo "installed $dest/proctor-sims-linux-$arch"
	done
fi
