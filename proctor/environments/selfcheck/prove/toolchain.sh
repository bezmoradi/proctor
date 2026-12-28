#!/bin/sh
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/prove/lib.sh
project toolchain
code <<'G'
func Same(a int8) int8 { return a }

func Other(a int8) int8 { return -a }
G
rules <<'Y'
  - { id: ONE, name: n, function: calc.Same, ensures: ["result == a"] }
  - { id: TWO, name: n, function: calc.Other, requires: ["a == 1"], ensures: ["result == 1"] }
  - { id: THREE, name: n, function: calc.Other, requires: ["a > 0"], ensures: ["result < 0"] }
Y
echo "== no go command"
mkdir "$tmp/few" || exit 9
for program in proctor git; do ln -s "$(command -v $program)" "$tmp/few/$program" || exit 9; done
PATH=$tmp/few proctor prove --log off 2>&1
echo "exit $?"
go_wrapper <<'W'
echo "$1" >>"$tmp/asked"
case $1:$(cat "$tmp/plays") in
list:module) "$real" "$@" | sed 's/"GoVersion": "1.24"/"GoVersion": "1.99"/' ;;
env:command) "$real" "$@" | sed -E 's/go1\.[0-9.]+/go1.99.0/' ;;
test:broken) echo "the linker is on strike" >&2; exit 1 ;;
*) exec "$real" "$@" ;;
esac
W
newer() {
	echo "== $1"
	echo "$2" >"$tmp/plays"
	prove | sed -E 's/go1\.99/NEW/g; s/go1\.[0-9.]+/GO/g; s/NEW/go1.99/g'
}
newer "one build for a package" nothing
echo "builds: $(grep -c test "$tmp/asked")"
newer "a build that fails" broken
newer "a module for a newer Go" module
printf 'package calc\n\nvar wrong int = "x"\n' >calc/wrong.go
newer "code only a newer go command takes" command
