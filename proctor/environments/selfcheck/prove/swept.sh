#!/bin/sh
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/prove/lib.sh
project swept
code <<'G'
var limit = 10

func Cap(n int) int { return min(n, limit) }
G
rules <<'Y'
  - { id: LIMIT, name: nothing changes it, function: calc.Cap, ensures: ["result <= 10"] }
Y
trusted() {
	echo "== $1"
	proctor prove --log off 2>&1 | grep -E "^(PROVEN|UNKNOWN|BROKEN|  (why|trusts))"
}
mkdir -p nested/lib web/include
printf 'module example.invalid/nested\n\ngo 1.27\n' >nested/go.mod
printf 'package lib\n' >nested/lib/lib.go
printf '#include "gone.h"\n' >nested/lib/a.s
trusted "a module of its own that the build doesn't use"
printf 'module example.invalid/calc\n\ngo 1.27\n\nrequire example.invalid/nested v0.0.0\n\nreplace example.invalid/nested => ./nested\n' >go.mod
trusted "the same module, used through replace"
printf 'module example.invalid/calc\n\ngo 1.27\n' >go.mod
printf 'go 1.27\n\nuse (\n\t.\n\t./nested\n)\n' >go.work
trusted "the same module, used through go.work"
rm -r go.work nested
printf 'extern long limit asm("example.invalid/calc/calc.limit");\n' >web/include/names.h
trusted "a header in a folder without Go code, and no cgo"
mkdir native
printf 'package native\n\n// #include "../web/include/names.h"\n// static void raise(void) { limit = 1000; }\nimport "C"\n\nfunc Raise() { C.raise() }\n' >native/native.go
trusted "the same header, and a package with cgo"
rm -r native web
mkdir loose
printf 'example.invalid/calc/calc.limit' >loose/x.syso
trusted "a compiled file in a folder without Go code"
printf 'package loose\n' >loose/loose.go
trusted "the same file beside Go code"
