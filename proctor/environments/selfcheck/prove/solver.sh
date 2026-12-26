#!/bin/sh
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/prove/lib.sh
beside=$(dirname "$(command -v proctor)")
[ -f "$beside/proctor-z3" ] || { echo "no proctor-z3 beside $beside/proctor"; exit 9; }
project solver
code <<'G'
func Same(a int) int { return a }
G
rules <<'Y'
  - { id: SAME, name: n, function: calc.Same, ensures: ["result == a"] }
Y
mkdir "$tmp/bin" || exit 9
cp "$beside/proctor" "$tmp/bin/proctor" || exit 9
PATH=$tmp/bin:$PATH
GOCACHE=$(go env GOCACHE) || exit 9
export GOCACHE HOME="$tmp/home" XDG_CACHE_HOME="$tmp/home/cache" HTTPS_PROXY=http://127.0.0.1:1
mkdir "$HOME" || exit 9
cache=$XDG_CACHE_HOME
[ "$(uname)" != Darwin ] || cache=$HOME/Library/Caches
said() {
	echo "== $1"
	prove | sed -E 's/SHA-256 [0-9a-f]{64}/SHA-256 X/; s/pins [0-9a-f]{64}/pins X/; s/(linux|darwin)-(amd64|arm64)/PLATFORM/; s/z3_solver-[A-Za-z0-9_.-]+whl/WHEEL/g; s#home/Library/Caches#home/cache#'
	[ ! -e "$tmp/ran" ] || echo "another program ran"
	rm -f "$tmp/ran"
}
another() {
	printf '#!/bin/sh\ntouch "%s"\necho unsat\n' "$tmp/ran" >"$1" && chmod 755 "$1" || exit 9
}
said missing-and-no-network
kept=$(find "$cache/proctor/z3" -mindepth 1 -maxdepth 1 -type d | wc -l | tr -d ' ')
echo "folders left: $kept"
another "$tmp/bin/z3"
said missing-with-a-z3-of-your-own-beside
place=$cache/proctor/z3/5.5.0-$(uname -s | tr '[:upper:]' '[:lower:]')-$(uname -m | sed 's/x86_64/amd64/; s/aarch64/arm64/')
mkdir "$place" && chmod 755 "$place" && cp "$beside/proctor-z3" "$place/proctor-z3" && chmod 755 "$place/proctor-z3" || exit 9
said from-the-cache-with-a-z3-of-your-own-beside
another "$tmp/bin/proctor-z3"
said another-program-beside
rm "$tmp/bin/proctor-z3"
another "$place/proctor-z3"
said another-program-in-the-cache
