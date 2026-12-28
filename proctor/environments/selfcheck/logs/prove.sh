#!/bin/sh
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/prove/lib.sh
project logs
code <<'G'
func Add(a, b int64) int64 { return a + b }
G
rules <<'Y'
  - id: ADD-001
    name: a sum is never below its first part
    function: calc.Add
    ensures: ["result >= a"]
Y
proctor prove
