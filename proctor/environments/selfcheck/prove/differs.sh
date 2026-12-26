#!/bin/sh
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/prove/differing.sh
differs nothing '' <<'Y'
  - { id: SAME, name: n, function: calc.Same, ensures: ["result == a"] }
Y
differs a-value 's/return a }/if a == 7 { return 8 }; return a }/' <<'Y'
  - { id: SAME, name: n, function: calc.Same, ensures: ["result == a"] }
Y
differs one-edge '/int64/s/return a }/if a == -9223372036854775808 { return 0 }; return a }/' <<'Y'
  - { id: WIDE, name: n, function: calc.Wide, ensures: ["result == a"] }
Y
differs one-path 's/a - 7000000/a - 7000001/' <<'Y'
  - { id: PATH, name: n, function: calc.Path, ensures: ["result == 1 || result == 100"] }
Y
differs a-rule-only-the-formula-breaks 's/return a }/if a == 7 { return 6 }; return a }/' <<'Y'
  - { id: BREAKS, name: n, function: calc.Same, requires: ["a == 7"], ensures: ["result < 7"] }
Y
