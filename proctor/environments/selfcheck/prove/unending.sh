#!/bin/sh
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/prove/climbing.sh
state() { sed -E '/may never reach/ { s/ = -?[0-9]+/ = N/g; s/ = (nil|\[[^]]*\])( \([^)]*\))?/ = LIST/g; }'; }
{
	climb FALL-1 'a number that rises' 'n == 1000' 'result >= 0' 'keeps: ["at >= 0"], decreases: at'
	climb FALL-2 'a number that falls below zero' 'n == 1000' 'result >= 0' 'keeps: ["at >= 0"], decreases: 3 - at'
	climb FALL-3 'a number that is not given' 'n == 1000' 'result >= 0' 'keeps: ["at >= 0"]'
	climb ENOUGH-1 'rules that say too little' 'n == 1000' 'result == 1000' 'keeps: ["at >= 0"], decreases: n - at'
	cat <<'Y'
  - { id: FIND-1, name: a search without the rule about the items behind hi, function: calc.Find, requires: ["sorted(x)"], ensures: ["result != -1 || every(i, 0, len(x), x[i] != t)"], loops: [{ loop: "for lo < hi", keeps: ["every(k, 0, lo, x[k] < t)"], decreases: hi - lo }] }
  - { id: FIND-2, name: a search without an entry for its loop, function: calc.Find, ensures: ["true"] }
  - { id: READS-2, name: a rule that reads behind the list after the last turn, function: calc.Total, requires: ["len(x) > 0", "every(k, 0, len(x), x[k] == 7)"], ensures: ["true"], loops: [{ loop: "for _, v := range x", keeps: ["x[turns] == 7"] }] }
  - { id: STUCK-1, name: a loop that never ends for some numbers, function: calc.Stuck, requires: ["n >= 0"], ensures: ["result == 0"], loops: [{ loop: "for at > 0", keeps: ["at >= 0"], decreases: at }] }
  - { id: FOREVER-1, name: a loop that never ends proves nothing, function: calc.Forever, ensures: ["false"], loops: [{ loop: "for n == n", keeps: ["true"] }] }
Y
} | rules
prove | state
