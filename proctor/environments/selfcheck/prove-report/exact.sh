#!/bin/sh
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/prove-report/lib.sh
project exact
code <<'G'
func Same(a uint64, b int64) uint64 { return a }
G
rules <<'Y'
  - id: LARGE
    name: "say \"no\"\tor\n\e[31mred\e[0m \x9b1m \u202Eback <b>"
    function: calc.Same
    requires: ["a == 18446744073709551615", "b == -9007199254740993"]
    ensures: ["result < 18446744073709551615"]
Y
document
