#!/bin/sh
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/prove/lib.sh
project slow
mkdir waits spins
printf 'package waits\n\nimport "time"\n\nfunc init() { time.Sleep(12 * time.Second) }\n\nfunc Same(a int8) int8 { return a }\n' >waits/a.go
printf 'package spins\n\nfunc init() {\n\tfor {\n\t}\n}\n\nfunc Same(a int8) int8 { return a }\n' >spins/a.go
rules <<'Y'
  - { id: WAITS, name: n, function: waits.Same, ensures: ["result == a"] }
  - { id: SPINS, name: n, function: spins.Same, ensures: ["result == a"] }
Y
prove
