#!/bin/sh
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/prove/lib.sh
project long
code <<'G'
func Same(a int) int { return a }

func Both(x, y []int) int { return len(x) + len(y) }
G
repeated() { awk -v n="$1" -v part="$2" -v between="$3" 'BEGIN { for (i = 0; i < n; i++) printf "%s%s", i ? between : "", part }'; }
rules <<Y
  - { id: SIXTY, name: sixty parts, function: calc.Same, ensures: ["$(repeated 60 'result == a' ' && ')"] }
  - { id: CHOICES, name: a table of inputs, function: calc.Same, ensures: ["$(awk 'BEGIN { for (i = 0; i < 25; i++) printf "a == %d && result == %d || ", i, i }')a > 24 || a < 0"] }
  - { id: DEEP, name: a hundred times not, function: calc.Same, ensures: ["$(repeated 100 '!' '')(result == a)"] }
  - { id: TOO-LONG, name: one part too many, function: calc.Same, ensures: ["$(repeated 251 'result == a' ' && ')"] }
  - { id: TOO-DEEP, name: twenty thousand times not, function: calc.Same, ensures: ["$(repeated 20000 '!' '')(result == a)"] }
  - { id: SPARE, name: the room to spare is told apart from the items, function: calc.Both, requires: ["len(x) == 0", "len(y) == 1", "!apart(x, y)"], ensures: ["result == 0"] }
Y
prove
