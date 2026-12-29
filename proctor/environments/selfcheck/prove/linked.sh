#!/bin/sh
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/prove/lib.sh
project linked
code <<'G'
var limit = 10

func Cap(n int) int { return min(n, limit) }
G
rules <<'Y'
  - { id: LIMIT, name: nothing changes it, function: calc.Cap, ensures: ["result <= 10"] }
Y
writer='package other\n\nimport _ "unsafe"\n\n//go:linkname limit example.invalid/calc/calc.limit\nvar limit int\n\nfunc Raise() { limit = 1000 }\n'
trusted() {
	echo "== $1"
	proctor prove --log off 2>&1 | grep -E "^(PROVEN|UNKNOWN|BROKEN|  (why|trusts))"
}
built() {
	printf 'package main\n\nimport (\n\t"fmt"\n\n\t"example.invalid/calc/calc"\n\tother "example.invalid/calc/%s"\n)\n\nfunc main() {\n\tother.Raise()\n\tfmt.Println("the program gives", calc.Cap(5000))\n}\n' "$2" >cmd/main.go
	trusted "$1"
	go run ./cmd
}
mkdir -p cmd .other .git/other "$tmp/far/deep"
printf "$writer" >.other/other.go
built "a folder whose name starts with a dot" .other
rm -r .other
printf "$writer" >.git/other/other.go
built "a folder in .git" .git/other
rm -r .git/other
printf "$writer" >"$tmp/far/deep/other.go"
ln -s "$tmp/far" linked
built "a folder behind a link" linked/deep
printf '//go:build never\n\n' | cat - "$tmp/far/deep/other.go" >"$tmp/far/deep/left.go"
rm "$tmp/far/deep/other.go"
trusted "the same folder, with a file that the build leaves out"
rm -r cmd linked "$tmp/far"
mkdir -p nested/lib loop
printf 'module example.invalid/nested\n\ngo 1.24\n' >nested/go.mod
printf "$writer" >nested/lib/other.go
ln -s .. loop/up
ln -s "$r" loop/all
ln -s gone loop/broken
ln -s ../nested loop/nested
trusted "links in a circle, a broken one, and one to a module that the build doesn't use"
rm -r loop nested
mkdir -p areal
case $(go env GOARCH) in
arm64) move='MOVD $1000, R0\n\tMOVD R0, ·limit(SB)' ;;
amd64) move='MOVQ $1000, ·limit(SB)' ;;
*) exit 9 ;;
esac
{
	printf '#include "textflag.h"\n\n'
	printf 'TEXT ·raise(SB), NOSPLIT, $0\n\t%b\n\tRET\n' "$move"
} >areal/raise.s
printf 'package areal\n\nvar limit = 10\n\nfunc raise()\n\nfunc Cap(n int) int { return min(n, limit) }\n' >areal/areal.go
ln -s areal lib
code <<'G'
import "example.invalid/calc/lib"

func Cap(n int) int { return areal.Cap(n) }
G
trusted "assembly of a called package behind a link"
printf '#ifdef NEVER\n`\n#endif\n' | cat - areal/raise.s >lone.s
mv lone.s areal/raise.s
sed 's#calc/lib#calc/areal#' calc/calc.go >direct.go
mv direct.go calc/calc.go
trusted "the same assembly without the link, after a lone backtick"
