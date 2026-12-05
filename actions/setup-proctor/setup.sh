#!/usr/bin/env bash
set -euo pipefail
LC_ALL=C
export LC_ALL

repo=bezmoradi/proctor
workflow="$repo/.github/workflows/release.yml"
file_name='[A-Za-z0-9_-][A-Za-z0-9._-]*'

fail() {
	printf '::error title=setup-proctor::%s\n' "$1"
	exit 1
}

shown() {
	printf '%s' "$1" | tr -c 'A-Za-z0-9._+/-' '?' | cut -c1-80
}

sha256_of() {
	local sum
	if command -v sha256sum >/dev/null 2>&1; then
		sum=$(sha256sum "$1")
	else
		sum=$(shasum -a 256 "$1")
	fi
	printf '%s\n' "${sum%% *}"
}

sums_well_formed() {
	! grep -Evx "[0-9a-f]{64}  $file_name" "$1" >/dev/null
}

for var in RUNNER_TEMP GITHUB_OUTPUT; do
	[ -n "${!var-}" ] || fail "$var isn't set; setup-proctor runs as a step of a GitHub Actions job."
done

version=${SETUP_PROCTOR_VERSION-}
pin=${SETUP_PROCTOR_SHA256-}
dir=${SETUP_PROCTOR_INSTALL_DIR-}

if [ "$version" != latest ] && ! [[ $version =~ ^[0-9]+\.[0-9]+(\.[0-9]+)?$ ]]; then
	fail "version is '$(shown "$version")', not latest, a release series MAJOR.MINOR such as 0.8, or a release version MAJOR.MINOR.PATCH such as 0.8.1, without a v."
fi
if [ -n "$pin" ]; then
	[[ $pin =~ ^[0-9a-f]{64}$ ]] || fail "sha256 isn't 64 lower-case hexadecimal digits."
	[[ $version =~ ^[0-9]+\.[0-9]+\.[0-9]+$ ]] || fail "sha256 pins one release's archive, so give that release's version MAJOR.MINOR.PATCH too, not $version."
fi
if [ -n "$dir" ]; then
	! [[ $dir =~ [[:cntrl:]] ]] || fail "install-dir holds a control character."
fi

if [ "$version" = latest ]; then
	command -v gh >/dev/null 2>&1 || fail "gh isn't installed, and setup-proctor asks GitHub for the latest release with it."
	tag=$(gh release view -R "$repo" --json tagName --jq .tagName) || fail "couldn't ask GitHub for the latest release of $repo."
	[[ $tag =~ ^v[0-9]+\.[0-9]+\.[0-9]+$ ]] || fail "the latest release of $repo is tagged '$(shown "$tag")', not vMAJOR.MINOR.PATCH."
	version=${tag#v}
elif [[ $version =~ ^[0-9]+\.[0-9]+$ ]]; then
	command -v gh >/dev/null 2>&1 || fail "gh isn't installed, and setup-proctor asks GitHub for the newest release of series $version with it."
	tags=$(gh api --paginate "repos/$repo/releases?per_page=100" --jq '.[] | select(.draft == false and .prerelease == false) | .tag_name') || fail "couldn't ask GitHub for the releases of $repo."
	tag=$(printf '%s\n' "$tags" | { grep -Ex "v${version//./\\.}\.(0|[1-9][0-9]*)" || true; } | sort -t. -k3,3n | tail -n 1)
	[ -n "$tag" ] || fail "$repo has no published release of series $version, tagged v$version.PATCH; see https://github.com/$repo/releases."
	version=${tag#v}
else
	tag="v$version"
fi
{
	echo "version=$version"
	echo "tag=$tag"
} >>"$GITHUB_OUTPUT"

for var in GITHUB_PATH RUNNER_OS RUNNER_ARCH; do
	[ -n "${!var-}" ] || fail "$var isn't set; setup-proctor runs as a step of a GitHub Actions job."
done
for tool in gh curl tar; do
	command -v "$tool" >/dev/null 2>&1 || fail "$tool isn't installed, and setup-proctor needs it."
done
case $RUNNER_OS in
Linux) os=linux ;;
macOS) os=darwin ;;
*) os= ;;
esac
case $RUNNER_ARCH in
X64) arch=amd64 ;;
ARM64) arch=arm64 ;;
*) arch= ;;
esac
if [ -z "$os" ] || [ -z "$arch" ]; then
	fail "this runner is $(shown "$RUNNER_OS")/$(shown "$RUNNER_ARCH"), and Proctor's releases are built only for linux/amd64, linux/arm64, darwin/amd64 and darwin/arm64."
fi

if [ -n "$dir" ]; then
	case $dir in
	/*) ;;
	*) dir="$PWD/$dir" ;;
	esac
	if [ -L "$dir" ] || { [ -e "$dir" ] && { [ ! -d "$dir" ] || [ -n "$(ls -A "$dir")" ]; }; }; then
		fail "install-dir $dir isn't a new or empty folder; setup-proctor installs only into one, so no other program sits beside Proctor's drivers."
	fi
fi

name="proctor-$version-$os-$arch"
work=$(mktemp -d "$RUNNER_TEMP/setup-proctor.XXXXXX")
dl="$work/download"
mkdir "$dl"
base="https://github.com/$repo/releases/download/$tag"
for file in "$name.tar.gz" SHA256SUMS; do
	curl -fsSL --proto '=https' --tlsv1.2 --retry 3 -o "$dl/$file" "$base/$file" || fail "couldn't download $base/$file."
done

archive_sum=$(sha256_of "$dl/$name.tar.gz")
if [ -n "$pin" ] && [ "$archive_sum" != "$pin" ]; then
	fail "$name.tar.gz has SHA-256 $archive_sum, not the sha256 input $pin."
fi
for file in "$name.tar.gz" SHA256SUMS; do
	if ! gh attestation verify "$dl/$file" -R "$repo" --signer-workflow "$workflow" \
		--source-ref "refs/tags/$tag" --deny-self-hosted-runners >/dev/null; then
		fail "$file of $tag has no valid attestation signed by $workflow for refs/tags/$tag on a GitHub-hosted runner, so it isn't Proctor's release."
	fi
done
sums_well_formed "$dl/SHA256SUMS" || fail "the SHA256SUMS of $tag has a line that isn't a SHA-256 and a file name."
listed=$(awk -v n="$name.tar.gz" '$2 == n { print $1 }' "$dl/SHA256SUMS")
[[ $listed =~ ^[0-9a-f]{64}$ ]] || fail "the SHA256SUMS of $tag has no single line for $name.tar.gz."
[ "$archive_sum" = "$listed" ] || fail "$name.tar.gz has SHA-256 $archive_sum, not $listed as the SHA256SUMS of $tag lists."

entries=$(tar -tzf "$dl/$name.tar.gz") || fail "couldn't read $name.tar.gz."
if printf '%s\n' "$entries" | grep -Evx "${name//./\\.}/($file_name)?" >/dev/null; then
	fail "$name.tar.gz holds an entry outside $name/, in a subfolder, or with a name that starts with a dot."
fi
tar -xzf "$dl/$name.tar.gz" -C "$work" --no-same-owner || fail "couldn't unpack $name.tar.gz."
rm -rf "$dl"
pkg="$work/$name"
[ -d "$pkg" ] && [ ! -L "$pkg" ] || fail "$name.tar.gz holds no folder $name."
inner="$pkg/SHA256SUMS"
[ -f "$inner" ] && [ ! -L "$inner" ] || fail "$name.tar.gz holds no $name/SHA256SUMS."
sums_well_formed "$inner" || fail "$name/SHA256SUMS has a line that isn't a SHA-256 and a file name."
while read -r sum file; do
	path="$pkg/$file"
	[ -f "$path" ] && [ ! -L "$path" ] || fail "$name/SHA256SUMS lists $file, which $name.tar.gz doesn't hold as a file."
	[ "$(sha256_of "$path")" = "$sum" ] || fail "$file in $name.tar.gz doesn't match its SHA-256 in $name/SHA256SUMS."
done <"$inner"
for path in "$pkg"/*; do
	file=${path##*/}
	[ "$file" = SHA256SUMS ] && continue
	[ "$(awk -v n="$file" '$2 == n' "$inner" | wc -l)" -eq 1 ] || fail "$name.tar.gz holds $file, which $name/SHA256SUMS doesn't list once."
done
[ -x "$pkg/proctor" ] || fail "$name.tar.gz holds no program proctor."
compgen -G "$pkg/proctor-driver-*" >/dev/null || fail "$name.tar.gz holds no drivers."
got=$("$pkg/proctor" version) || fail "the downloaded proctor doesn't run from $RUNNER_TEMP."
[ "$got" = "$version" ] || fail "the downloaded proctor reports version '$(shown "$got")', not $version."

bin=$pkg
if [ -n "$dir" ]; then
	mkdir -p "$dir"
	for path in "$pkg"/*; do
		mv "$path" "$dir/"
	done
	bin=$dir
fi
echo "$bin" >>"$GITHUB_PATH"
echo "bin=$bin" >>"$GITHUB_OUTPUT"
echo "Proctor $tag for $os/$arch in $bin: archive SHA-256 $archive_sum, attested with SHA256SUMS by $workflow for refs/tags/$tag; proctor SHA-256 $(sha256_of "$bin/proctor")."
