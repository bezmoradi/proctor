#!/bin/sh
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/prove/climbing.sh
rules <<'Y'
  - { id: FIND-1, name: a search without the rule about the items behind hi, function: calc.Find, requires: ["sorted(x)"], ensures: ["result != -1 || every(i, 0, len(x), x[i] != t)"], loops: [{ loop: "for lo < hi", keeps: ["every(k, 0, lo, x[k] < t)"], decreases: hi - lo }] }
  - { id: FIND-2, name: a search without an entry for its loop, function: calc.Find, ensures: ["true"] }
Y
prove | state
