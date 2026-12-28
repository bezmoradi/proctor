#!/bin/sh
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/review/lib.sh
unset CI GITHUB_ACTIONS PROCTOR_NO_UPDATE_CHECK
export HOME="$tmp/home" XDG_CACHE_HOME="$tmp/home/Library/Caches"
mkdir -p "$XDG_CACHE_HOME/proctor" || exit 9
chmod 700 "$XDG_CACHE_HOME/proctor"
version=$(proctor version 2>/dev/null) || exit 9

repo update
answered() {
	printf '{"source":"https://api.github.com/repos/bezmoradi/proctor/releases/latest","checked":"%s","latest":"%s"}\n' "$(date -u +%Y-%m-%dT%H:%M:%SZ)" "$1" >"$XDG_CACHE_HOME/proctor/update-check.json"
}
told() {
	echo "== $1"
	printf 'project: update\nmanifest: manifest.yaml\n%s\n' "$2" >proctor/proctor.yaml
	proctor validate >"$tmp/said" 2>&1
	sed -nE "/^proctor [0-9.]+ is available/s#you have $version#you have VERSION#p" "$tmp/said" >"$tmp/note"
	[ -s "$tmp/note" ] || echo nothing >"$tmp/note"
	cat "$tmp/note"
}
answered v99.2.0
told newer ''
told newer-than-the-project "requires: { proctor: '99.0' }"
told much-newer-than-the-project "requires: { proctor: '98.0' }"
told of-the-projects-series "requires: { proctor: '99.2' }"
told older-than-the-project "requires: { proctor: '99.3' }"
told project-names-no-series "requires: { proctor: latest }"
answered "v${version%%-*}"
case $version in
0.0.0-*) want='proctor 0.0.0 is available (you have VERSION). To update:' ;;
*) want=nothing ;;
esac
[ "$(told the-release-this-build-came-after '' | sed 1d)" = "$want" ] && echo "== the-release-this-build-came-after: as it should"
