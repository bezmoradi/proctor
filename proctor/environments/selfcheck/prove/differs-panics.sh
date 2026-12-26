#!/bin/sh
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/prove/differing.sh
differs a-panic-only-the-function-has 's/Div(a, b int8) int8 {/& if a == 7 \&\& b == 0 { return a \/ b };/' <<'Y'
  - { id: DIV, name: n, function: calc.Div, requires: ["a == 7"], ensures: ["true"] }
Y
differs an-explicit-panic-only-the-function-has 's/Same(a int8) int8 {/& if a == 7 { panic(a) };/' <<'Y'
  - { id: SAME, name: n, function: calc.Same, ensures: ["result == a"] }
Y
differs a-panic-only-the-formula-has 's/Bare(a int8) int8 {/& if a == 0 { return 9 };/' <<'Y'
  - { id: ALLOWED, name: n, function: calc.Bare, ensures: ["true"] }
  - { id: LEFT-OUT, name: n, function: calc.Bare, requires: ["a != 0"], ensures: ["true"] }
Y
differs another-kind-of-panic 's/Bare(a int8) int8 {/& if a == 0 { panic(1) };/' <<'Y'
  - { id: ALLOWED, name: n, function: calc.Bare, ensures: ["true"] }
Y
differs a-negative-shift-that-does-not-panic 's/Shift(a int8) int8 {/& if a < 0 { return 1 << uint8(a) };/' <<'Y'
  - { id: SHIFT, name: n, function: calc.Shift, requires: ["a == -1"], ensures: ["true"] }
Y
differs no-explicit-panic 's/panic("seven")/return a/' <<'Y'
  - { id: STOP, name: n, function: calc.Stop, requires: ["a != 7"], ensures: ["result == a"] }
Y
