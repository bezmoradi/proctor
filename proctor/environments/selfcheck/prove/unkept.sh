#!/bin/sh
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/prove/climbing.sh
turns() { sed -E '/, turns = /s/turns = [0-9]+/turns = N/'; }
{
	climb SEEN-1 'a rule a real run breaks, although every turn can be followed' 'n == 5' 'result == 6' 'keeps: ["at <= 3"], decreases: n - at'
	climb START-1 'a rule that is false for one number before the first turn' '0 <= n && n <= 100000' 'result >= 0' 'keeps: ["n * n != 152399025"], decreases: n - at'
	climb TURN-1 'a rule that holds but that a turn alone does not keep' 'n == 1000' 'result >= 0' 'keeps: ["at != 7"], decreases: n - at'
	cat <<'Y'
  - { id: PANIC-1, name: a panic the rules do not rule out, function: calc.Divide, requires: ["n == 1000"], ensures: ["true"], loops: [{ loop: "for at < n", keeps: ["out <= 0 || out > 0"], decreases: n - at }] }
  - { id: PANIC-2, name: a rule that rules it out, function: calc.Divide, requires: ["n == 1000"], ensures: ["true"], loops: [{ loop: "for at < n", keeps: ["at == 2 * turns"], decreases: n - at }] }
  - { id: READS-1, name: a rule that reads behind the list in a real run, function: calc.Total, requires: ["len(x) == 2", "x[0] == 7 && x[1] == 7"], ensures: ["total == 14"], loops: [{ loop: "for _, v := range x", keeps: ["x[turns + 1] == 7"] }] }
Y
} | rules
prove | turns | sed -E 's/out = -?[0-9]+/out = N/'
