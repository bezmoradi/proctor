#!/bin/sh
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/prove/lib.sh
project builds
code <<'G'
func Rate(a int8) int8 { return fast(a) }
G
printf '//go:build fast\n\npackage calc\n\nfunc Speed(a int8) int8 { return 9 }\n' >calc/fast.go
printf '//go:build !fast\n\npackage calc\n\nfunc Speed(a int8) int8 { return 1 }\n' >calc/slow.go
printf 'package calc\n\nfunc fast(a int8) int8 { return a }\n' >calc/helper.go
mkdir app loud onlytests
cat >app/main.go <<'G'
package main

import "os"

type (
	int    struct{}
	string struct{}
	error  struct{}
	uint8  = int8
)

const true = false

func len() {}

func recover() {}

func reflect() {}

func testing() {}

func half(a int8) int8 { return a / 2 }

func init() { os.Stdout.WriteString("the package starts\n") }

func main() { os.Exit(3) }
G
cat >app/main_test.go <<'G'
package main

import (
	"os"
	"testing"
)

func helper() {}

func TestMain(m *testing.M) { os.Exit(4) }
G
cat >app/outside_test.go <<'G'
package main_test

import "testing"

func TestNothing(t *testing.T) { t.Fatal("this must not run") }
G
cat >loud/loud.go <<'G'
package loud

import (
	"fmt"
	"os"
)

func init() {
	for i := range 5000 {
		fmt.Println("0 int8", i)
		fmt.Fprintln(os.Stderr, "0 int8", i)
	}
}

func Same(a int8) int8 { return a }
G
printf 'package onlytests\n\nfunc Same(a int8) int8 { return a }\n' >onlytests/only_test.go
files() {
	find . -type f -exec cksum {} + | sort -k 3
	find . -type d | sort
}
files >"$tmp/before"
rules <<'Y'
  - { id: FAST, name: n, function: calc.Speed, ensures: ["result == 9"] }
  - { id: SLOW, name: n, function: calc.Speed, requires: ["a == 1"], ensures: ["result == 1"] }
Y
echo "== the tag fast in GOFLAGS"
(export GOFLAGS=-tags=fast; prove)
echo "== no tag"
rules <<'Y'
  - { id: SLOW, name: n, function: calc.Speed, ensures: ["result == 1"] }
Y
prove
rules <<'Y'
  - { id: MAIN-1, name: an unexported function of package main, function: app.half, ensures: ["result <= 63"] }
  - { id: MAIN-2, name: n, function: app.half, requires: ["a >= 126"], ensures: ["result < 63"] }
  - { id: LOUD, name: a package that prints on start, function: loud.Same, ensures: ["result == a"] }
  - { id: TESTS, name: a folder that holds only tests, function: onlytests.Same, ensures: ["true"] }
Y
echo "== packages"
prove
echo "== an overlay of your own"
(export GOFLAGS="-overlay=$tmp/overlay.json"; prove)
rm -r proctor/proofs/rules.yaml
files | grep -v rules.yaml >"$tmp/after"
grep -v rules.yaml "$tmp/before" | cmp - "$tmp/after" && echo "the checkout is as it was"
echo "left in TMPDIR: $(find "$TMPDIR" -mindepth 1 | wc -l | tr -d ' ')"
