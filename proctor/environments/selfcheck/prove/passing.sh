#!/bin/sh
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/prove/lib.sh
project passing
code <<'G'
var limit = 10

func Cap(n int) int { return min(n, limit) }
G
mkdir far
printf '//go:build never\n\npackage far\n\nimport _ "unsafe"\n\n//go:linkname limit example.invalid/calc/calc.limit\nvar limit int\n' >far/far.go
for n in 1 2 3 4 5 6 7 8 9; do
	echo "  - { id: CAP-$n, name: n, function: calc.Cap, ensures: [\"result <= 10\"] }"
done | every_rule
go_wrapper <<'X'
if [ -e "$tmp/fails" ] && case "$*" in *"$(cat "$tmp/fails")"*) true ;; *) false ;; esac; then
	[ -e "$tmp/always" ] || rm "$tmp/fails"
	cat "$tmp/says" >&2
	exit 1
fi
exec "$real" "$@"
X
settled() {
	echo "== $1"
	proctor prove --log off 2>&1 | grep -E "^(PROVEN|UNKNOWN|BROKEN|  (why|trusts))" | sed 's/CAP-[0-9]/CAP/' | LC_ALL=C sort | uniq -c | sed 's/^ *//'
}
settled "a file that the build leaves out, in another folder"
echo "fork/exec: resource temporarily unavailable" >"$tmp/says"
echo "env GOWORK" >"$tmp/fails"
settled "the modules can't be listed once"
echo "IgnoredGoFiles,IgnoredOtherFiles -- ." >"$tmp/fails"
settled "the files left out can't be listed once"
echo "planted" >"$tmp/says"
touch "$tmp/always"
echo "IgnoredGoFiles,IgnoredOtherFiles -- ." >"$tmp/fails"
settled "the files left out can never be listed"
echo "env GOWORK" >"$tmp/fails"
settled "the modules can never be listed"
