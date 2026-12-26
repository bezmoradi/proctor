#!/bin/sh
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/prove-report/lib.sh
project mistake
rules <<'Y'
  - { id: A, name: n, function: calc.Same, ensures: ["result == a"], file: x }
  - { id: B, name: n, function: calc.Same, ensures: ["result == a"], File: x }
  - { id: C, name: n, function: calc.Same, ensures: ["result == a"], "-": x }
Y
document
