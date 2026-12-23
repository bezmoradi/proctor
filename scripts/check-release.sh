#!/usr/bin/env bash
set -euo pipefail

usage() {
	echo "usage: scripts/check-release.sh VERSION DIR" >&2
	echo "  checks the archives and install.sh that scripts/release.sh VERSION DIR built" >&2
	exit 2
}

[ $# -eq 2 ] || usage
version=$1
dist=$(cd "$2" && pwd)
tmp=$(mktemp -d "${TMPDIR:-/tmp}/check-release.XXXXXX")
trap 'rm -rf "$tmp"' EXIT

fail() {
	echo "check-release: $*" >&2
	exit 1
}

if command -v sha256sum >/dev/null 2>&1; then
	check_sums() { sha256sum --strict -c SHA256SUMS; }
else
	check_sums() { shasum -a 256 --strict -c SHA256SUMS; }
fi

install=$dist/install.sh
(cd "$dist" && check_sums) || fail "a file differs from SHA256SUMS"
grep -qx "[0-9a-f]\{64\}  install.sh" "$dist/SHA256SUMS" || fail "SHA256SUMS doesn't list install.sh"
if grep -q '@[A-Z0-9_]*@' "$install" || ! sh -n "$install" || [ "$(grep -cxF "version='$version'" "$install")" != 1 ]; then
	fail "install.sh still holds a placeholder, doesn't parse, or doesn't carry version $version"
fi

for target in linux/amd64 linux/arm64 darwin/amd64 darwin/arm64; do
	os=${target%/*}
	arch=${target#*/}
	name=proctor-$version-$os-$arch
	sum=$(awk -v n="$name.tar.gz" 'NF == 2 && $2 == n { print $1 }' "$dist/SHA256SUMS")
	[[ $sum =~ ^[0-9a-f]{64}$ ]] || fail "SHA256SUMS doesn't list $name.tar.gz once"
	[ "$(grep -cxF "sha256_${os}_$arch='$sum'" "$install")" = 1 ] || fail "install.sh doesn't carry the SHA256SUMS checksum of $name.tar.gz"
	tar -xzf "$dist/$name.tar.gz" -C "$tmp" --no-same-owner
	(cd "$tmp/$name" && check_sums) || fail "a file in $name.tar.gz differs from its SHA256SUMS"
	programs=0
	for program in "$tmp/$name"/proctor*; do
		[ -x "$program" ] || fail "$name.tar.gz: ${program##*/} isn't executable"
		built=$(go version -m "$program" | awk '$1 == "build" && $2 ~ /^GO(OS|ARCH)=/ { sub(/.*=/, "", $2); v[$2] = 1 } END { for (k in v) print k }' | sort)
		[ "$built" = "$(printf '%s\n' "$os" "$arch" | sort)" ] || fail "$name.tar.gz: ${program##*/} is built for $(printf '%s' "$built" | tr '\n' ' '), not $target"
		programs=$((programs + 1))
	done
	[ "$programs" -ge 5 ] || fail "$name.tar.gz holds only $programs programs"
	echo "$name.tar.gz: $programs programs, each for $target"
done

host=$(go env GOHOSTOS)-$(go env GOHOSTARCH)
got=$("$tmp/proctor-$version-$host/proctor" version)
[ "$got" = "$version" ] || fail "the $host proctor reports version $got, not $version"
echo "The $host proctor reports version $version."
