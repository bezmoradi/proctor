#!/bin/sh
set -eu
[ $# = 1 ] || {
	echo "usage: scripts/place-z3.sh <folder of the built programs>" >&2
	exit 2
}
bin=$(cd "$1" && pwd -P)
tmp=$(mktemp -d "${TMPDIR:-/tmp}/place-z3.XXXXXX")
trap 'rm -rf "$tmp"' EXIT
trap 'exit 1' HUP INT TERM
GOENV=$(go env GOENV)
GOCACHE=$(go env GOCACHE)
GOMODCACHE=$(go env GOMODCACHE)
export GOENV GOCACHE GOMODCACHE HOME="$tmp/home" XDG_CACHE_HOME="$tmp/home/cache" PROCTOR_NO_UPDATE_CHECK=1
mkdir "$HOME" "$tmp/repository"
cd "$tmp/repository"
git init -q
"$bin/proctor" init >"$tmp/init"
sed '/^requires:/,/^  proctor:/d' proctor/proctor.yaml >"$tmp/config"
mv "$tmp/config" proctor/proctor.yaml
printf 'module example.invalid/same\n\ngo 1.24\n' >go.mod
printf 'package same\n\nfunc Same(a int) int { return a }\n' >same.go
printf 'proofs:\n  - { id: same, path: proofs/same.yaml }\n' >>proctor/manifest.yaml
mkdir proctor/proofs
printf 'proofs:\n  - { id: SAME, name: the solver answers, function: .Same, ensures: ["result == a"] }\n' >proctor/proofs/same.yaml
"$bin/proctor" prove
[ -f "$bin/proctor-z3" ] || find "$HOME" -type f -name proctor-z3 -exec mv {} "$bin/proctor-z3" \;
[ -f "$bin/proctor-z3" ] || {
	echo "place-z3: $bin/proctor proved the rule, but left no proctor-z3 in its cache" >&2
	exit 1
}
