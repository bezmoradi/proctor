#!/usr/bin/env bash
set -euo pipefail

usage() {
	echo "usage: scripts/release.sh VERSION [OUTDIR]" >&2
	echo "  VERSION like 0.1.0 or 0.1.0-draft.1; OUTDIR defaults to dist" >&2
	exit 2
}

[ $# -ge 1 ] && [ $# -le 2 ] || usage
version=$1
out=${2:-dist}
[[ $version =~ ^[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.-]+)?$ ]] || { echo "release: invalid version $version" >&2; usage; }

root=$(cd "$(dirname "$0")/.." && pwd)
cd "$root"

if [ -n "$(git status --porcelain)" ]; then
	echo "release: the working tree has uncommitted changes; commit or stash them first" >&2
	exit 1
fi
commit=$(git rev-parse HEAD)

if [ -e "$out" ]; then
	echo "release: $out already exists; remove it or choose another directory" >&2
	exit 1
fi
mkdir -p "$out"
out=$(cd "$out" && pwd)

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
		echo "release: drivers/$name: the name must match ^[a-z][a-z0-9_-]*\$" >&2
		exit 1
	fi
	if [ ! -f "$dir/go.mod" ]; then
		echo "release: drivers/$name has no go.mod; each one is its own module" >&2
		exit 1
	fi
	drivers="$drivers $name"
done
if [ -z "$drivers" ]; then
	echo "release: no drivers found under drivers/<name>/cmd/proctor-driver-<name>" >&2
	exit 1
fi
programs=".:./cmd/proctor .:./cmd/proctor-spy drivers/cli:./cmd/proctor-sandbox"
for d in $drivers; do programs="$programs drivers/$d:./cmd/proctor-driver-$d"; done
programs="$programs simulators:./cmd/proctor-sim"
targets="linux/amd64 linux/arm64 darwin/amd64 darwin/arm64"

goroot=$(go env GOROOT)
golicense=""
for f in "$goroot/LICENSE" "$goroot/../LICENSE"; do
	if [ -f "$f" ]; then
		golicense=$f
		break
	fi
done
if [ -z "$golicense" ]; then
	echo "release: the Go toolchain's LICENSE wasn't found near $goroot" >&2
	exit 1
fi

notices="$out/proctor-$version-NOTICES.txt"
{
	echo "Proctor $version, built from commit $commit with $(go version | cut -d' ' -f3)"
	echo "Programs: proctor proctor-sandbox proctor-spy proctor-sim$(for d in $drivers; do printf ' proctor-driver-%s' "$d"; done)"
	echo
	echo "==== Proctor ===="
	cat LICENSE
	echo
	echo "==== Go standard library ($(go version | cut -d' ' -f3)) ===="
	cat "$golicense"
	for p in $programs; do
		for t in $targets; do
			(cd "$root/${p%%:*}" && GOOS=${t%/*} GOARCH=${t#*/} GOWORK=off go list -deps -f '{{with .Module}}{{if not .Main}}{{.Path}} {{.Version}} {{.Dir}}{{end}}{{end}}' "${p#*:}")
		done
	done | sort -u |
		while read -r path ver dir; do
			case $path in
			proctor | proctor/* | github.com/bezmoradi/proctor/protocol) continue ;;
			esac
			found=0
			for f in "$dir"/LICENSE* "$dir"/NOTICE* "$dir"/COPYING*; do
				[ -f "$f" ] || continue
				echo
				echo "==== $path $ver: $(basename "$f") ===="
				cat "$f"
				found=1
			done
			if [ $found -eq 0 ]; then
				echo "release: no license file found for $path $ver" >&2
				exit 1
			fi
		done
} > "$notices"
echo "wrote $notices"

stage="$out/.stage"
linuxsum="$stage/linux.sum"
ldflags="-s -w -buildid= -X main.Version=$version"
trap 'rm -rf "$stage"' EXIT
mkdir "$stage"

json() {
	local text=${1//\\/\\\\}
	printf '"%s"' "${text//\"/\\\"}"
}

build_sims() {
	local os=$1 arch=$2 dest=$3
	mkdir -p "$dest"
	(
		cd "$root/simulators"
		CGO_ENABLED=0 GOOS=$os GOARCH=$arch GOWORK=off go build -trimpath -buildvcs=false \
			-ldflags "$ldflags" -o "$dest/proctor-sim" ./cmd/proctor-sim
	)
	CGO_ENABLED=0 GOOS=$os GOARCH=$arch GOWORK=off go build -trimpath -buildvcs=false \
		-ldflags "-s -w -buildid=" -o "$dest/proctor-spy" ./cmd/proctor-spy
}

build_archive() {
	local os=$1 arch=$2
	local name="proctor-$version-$os-$arch"
	local pkg="$stage/$name" pins="$stage/pins-$os-$arch"
	mkdir -p "$pkg" "$pins"
	(
		cd "$root/drivers/cli"
		CGO_ENABLED=0 GOOS=$os GOARCH=$arch GOWORK=off go build -trimpath -buildvcs=false \
			-ldflags "-s -w -buildid=" -o "$pkg/proctor-sandbox" ./cmd/proctor-sandbox
	)
	local sandbox_sum d extra
	sandbox_sum=$(cd "$pkg" && sum proctor-sandbox | cut -d' ' -f1)
	for d in $drivers; do
		extra=""
		[ "$d" != cli ] || extra="-X main.sandboxSHA256=$sandbox_sum"
		(
			cd "$root/drivers/$d"
			mod=$(GOWORK=off go list -m)
			CGO_ENABLED=0 GOOS=$os GOARCH=$arch GOWORK=off go build -trimpath -buildvcs=false \
				-ldflags "$ldflags -X $mod.Version=$version $extra" -o "$pkg/proctor-driver-$d" "./cmd/proctor-driver-$d"
		)
	done
	if [ "$os" = linux ]; then
		cp "$stage/sims-$arch/proctor-sim" "$stage/sims-$arch/proctor-spy" "$pkg/"
	else
		build_sims "$os" "$arch" "$pkg"
	fi
	(cd "$pkg" && for d in $drivers; do sum "proctor-driver-$d"; done) > "$pins/official.sum"
	echo "pinned for $os/$arch:"
	cat "$pins/official.sum"
	printf '{"Replace":{%s:%s,%s:%s}}\n' \
		"$(json "$root/internal/runner/official.sum")" "$(json "$pins/official.sum")" \
		"$(json "$root/internal/commands/linux.sum")" "$(json "$linuxsum")" > "$pins/overlay.json"
	CGO_ENABLED=0 GOOS=$os GOARCH=$arch GOWORK=off go build -trimpath -buildvcs=false -overlay "$pins/overlay.json" \
		-ldflags "-s -w -buildid= -X proctor/internal/commands.Version=$version" \
		-o "$pkg/proctor" ./cmd/proctor
	cp LICENSE "$pkg/LICENSE"
	cp "$notices" "$pkg/NOTICES.txt"
	(cd "$pkg" && sum * > "$pins/SHA256SUMS" && mv "$pins/SHA256SUMS" SHA256SUMS)
	COPYFILE_DISABLE=1 tar -C "$stage" -czf "$out/$name.tar.gz" "$name"
	echo "built $out/$name.tar.gz"
}

side_by_side() {
	local build=$1 t failed=""
	shift
	for t in "$@"; do
		(
			set -e
			"$build" "${t%/*}" "${t#*/}"
			echo passed > "$stage/$build-${t%/*}-${t#*/}.passed"
		) > "$stage/$build-${t%/*}-${t#*/}.log" 2>&1 &
	done
	wait
	for t in "$@"; do
		cat "$stage/$build-${t%/*}-${t#*/}.log"
		[ -e "$stage/$build-${t%/*}-${t#*/}.passed" ] || failed="$failed $t"
	done
	[ -z "$failed" ] || { echo "release: $build failed for$failed" >&2; exit 1; }
}

linux_sims() { build_sims "$1" "$2" "$stage/sims-$2"; }

linux_targets=$(printf '%s\n' $targets | grep '^linux/')
side_by_side linux_sims $linux_targets
for t in $linux_targets; do
	(cd "$stage/sims-${t#*/}" && for f in proctor-sim proctor-spy; do printf '%s  linux/%s/%s\n' "$(sum "$f" | cut -d' ' -f1)" "${t#*/}" "$f"; done)
done > "$linuxsum"
echo "pinned the linux programs:"
cat "$linuxsum"

side_by_side build_archive $targets
rm -rf "$stage"
trap - EXIT

(cd "$out" && sum proctor-"$version"-*.tar.gz > SHA256SUMS)
sh "$root/scripts/release-install.sh" "$version" "$out"
(cd "$out" && sum proctor-"$version"-* install.sh > SHA256SUMS.part && mv SHA256SUMS.part SHA256SUMS)
echo "wrote $out/SHA256SUMS"
cat "$out/SHA256SUMS"
