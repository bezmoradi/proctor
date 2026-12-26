#!/bin/sh
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/prove/lib.sh
project memory
code <<'G'
func Same(a, b int) int { return a }
G
rules <<'Y'
  - { id: WIDE, name: two large products differ, function: calc.Same, ensures: ["(a+1)*(b+3)*(a+5)*(b+7)*(a+9)*(b+11)*(a+13)*(b+15)*(a+17)*(b+19)*(a+21)*(b+23) != a*b*a*b*a*b*a*b*a*b*a*b + 7919"] }
Y
prove
