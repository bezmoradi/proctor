#!/bin/sh
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/prove/lib.sh
project symbols
store() {
	case $(go env GOARCH) in
	arm64) printf 'TEXT %s(SB), NOSPLIT, $0\n\tMOVD $1000, R0\n\tMOVD R0, %s(SB)\n\tRET\n' "$1" "$2" ;;
	amd64) printf 'TEXT %s(SB), NOSPLIT, $0\n\tMOVQ $1000, %s(SB)\n\tRET\n' "$1" "$2" ;;
	*) exit 9 ;;
	esac
}
code <<'G'
import _ "unsafe"

var limit = 10

var pushed = 10

var stored = 10

var included = 10

var ignored = 10

var object = 10

//go:linkname renamed example.invalid/calc/push.Renamed
var renamed = 10

var plain = 10

func setLimit()

func setIncluded()

func Raise() { setLimit(); setIncluded() }

func Cap(n int) int { return min(n, limit) }

func Pushed(n int) int { return min(n, pushed) }

func Stored(n int) int { return min(n, stored) }

func Included(n int) int { return min(n, included) }

func Ignored(n int) int { return min(n, ignored) }

func Object(n int) int { return min(n, object) }

func Renamed(n int) int { return min(n, renamed) }

func Plain(n int) int { return min(n, plain) }

func double(n int) int { return n + n }

func Double(n int) int { return double(n) }
G
{
	printf '#include "textflag.h"\n#include "names.h"\n\n'
	store ·setLimit ·limit
	printf '\n// plain is only named here\n'
	store ·setIncluded INCLUDED
} >calc/set.s
printf '#define INCLUDED ·included\n' >calc/names.h
printf 'TEXT ·setIgnored(SB), $0\n\tMOVD R0, ·ignored(SB)\n' >calc/set_s390x.s
printf 'example.invalid/calc/calc.object' >calc/x_s390x.syso
mkdir push cmd
cat >push/push.go <<'G'
package push

import _ "unsafe"

//go:linkname far example.invalid/calc/calc.pushed
var far int

var Renamed int

func setStored()

func Raise() { far, Renamed = 1000, 1000; setStored() }
G
{
	printf '#include "textflag.h"\n\n'
	store ·setStored example·invalid∕calc∕calc·stored
} >push/set.s
cat >cmd/main.go <<'G'
package main

import (
	"fmt"

	"example.invalid/calc/calc"
	"example.invalid/calc/push"
)

func main() {
	calc.Raise()
	push.Raise()
	for _, f := range []func(int) int{calc.Cap, calc.Pushed, calc.Stored, calc.Included, calc.Renamed, calc.Ignored, calc.Plain} {
		fmt.Println(f(5000))
	}
}
G
echo "== what the program gives"
go run ./cmd
trusted() { proctor prove --log off 2>&1 | grep -E "^(PROVEN|UNKNOWN|BROKEN|  (why|trusts))"; }
rules <<'Y'
  - { id: LIMIT, name: assembly of the package writes it, function: calc.Cap, ensures: ["result <= 10"] }
  - { id: PUSHED, name: another package has a second name for it, function: calc.Pushed, ensures: ["result <= 10"] }
  - { id: STORED, name: assembly of another package writes it, function: calc.Stored, ensures: ["result <= 10"] }
  - { id: INCLUDED, name: the name stands in a file that the assembly includes, function: calc.Included, ensures: ["result <= 10"] }
  - { id: RENAMED, name: another package holds it, function: calc.Renamed, ensures: ["result <= 10"] }
  - { id: IGNORED, name: assembly that this build leaves out, function: calc.Ignored, ensures: ["result <= 10"] }
  - { id: OBJECT, name: a compiled file that this build leaves out, function: calc.Object, ensures: ["result <= 10"] }
  - { id: PLAIN, name: assembly with only a comment about it, function: calc.Plain, ensures: ["result <= 10"] }
  - { id: DOUBLE, name: a function with a body can not be replaced, function: calc.Double, requires: ["n < 1000", "n > 0"], ensures: ["result == n + n"] }
Y
trusted
echo "== an include that is not there"
printf '#include "gone.h"\n' >calc/set_s390x.s
trusted | grep -A 1 PLAIN
echo "== a compiled file in the build"
printf 'example.invalid/calc/calc.object' >calc/x.syso
trusted | grep -A 1 OBJECT
