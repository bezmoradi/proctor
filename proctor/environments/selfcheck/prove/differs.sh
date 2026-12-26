#!/bin/sh
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/prove/differing.sh
differs nothing '' <<'Y'
  - { id: SAME, name: n, function: calc.Same, ensures: ["result == a"] }
Y
differs a-value 's/Same(a int8) int8 {/& if a == 7 { return 8 };/' <<'Y'
  - { id: SAME, name: n, function: calc.Same, ensures: ["result == a"] }
Y
differs one-edge 's/Wide(a int64) int64 {/& if a == -9223372036854775808 { return 0 };/' <<'Y'
  - { id: WIDE, name: n, function: calc.Wide, ensures: ["result == a"] }
Y
differs one-path 's/ - 7000000/ - 7000001/' <<'Y'
  - { id: PATH, name: n, function: calc.Path, ensures: ["result == 1 || result == 100"] }
Y
differs a-rule-only-the-formula-breaks 's/Same(a int8) int8 {/& if a == 7 { return 6 };/' <<'Y'
  - { id: BREAKS, name: n, function: calc.Same, requires: ["a == 7"], ensures: ["result < 7"] }
Y
