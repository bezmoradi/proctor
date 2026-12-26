#!/bin/sh
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/prove/lib.sh
project basics
code <<'G'
func Charge(spent, limit, amount int64) int64 {
	if amount <= 0 || amount > limit-spent {
		return spent
	}
	return spent + amount
}

func unchecked(spent, limit, amount int64) int64 {
	if amount <= 0 {
		return spent
	}
	return spent + amount
}

func Not(on bool) bool { return !on }
G
rules <<'Y'
  - id: LIMIT-001
    name: a charge never takes spending over the limit
    function: calc.Charge
    requires: ["spent >= 0", "limit >= spent"]
    ensures: ["result <= limit", "result >= spent"]
  - id: NOT-001
    name: Not answers the opposite
    function: calc.Not
    ensures: ["result != on"]
Y
prove
rules <<'Y'
  - id: LIMIT-002
    name: a charge nobody checks stays under the limit
    function: calc.unchecked
    requires: ["spent == 40", "limit == 41", "amount <= 2"]
    ensures: ["result >= spent", "result <= limit"]
  - id: NOT-002
    name: Not answers the same
    function: calc.Not
    requires: ["on"]
    ensures: ["result == on"]
Y
prove
