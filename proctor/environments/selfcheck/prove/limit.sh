#!/bin/sh
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/prove/lib.sh
project limit
code <<'G'
func Product(a, b uint32) uint64 { return uint64(a) * uint64(b) }
G
rules <<'Y'
  - { id: FACTORS, name: no two numbers have this product, function: calc.Product, requires: ["a > 1", "b > 1"], ensures: ["result != 4611686018427387847"] }
Y
prove
