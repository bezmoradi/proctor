#!/bin/sh
. proctor/environments/selfcheck/prove/lib.sh

document() {
	proctor prove --json "$@" >"$tmp/document" 2>"$tmp/notes"
	code=$?
	sed "s#$tmp#TMP#g" "$tmp/document"
	sed "s#$tmp#TMP#g" "$tmp/notes" >&2
	exit "$code"
}

four_verdicts() {
	code <<'G'
func Charge(spent, limit, amount int64, on bool) int64 {
	if !on || amount <= 0 {
		return spent
	}
	return spent + amount
}

func Half(a, b int8) int8 { return a / b }

func Loop(n int) int {
	for n > 0 {
		n--
	}
	return n
}

func Not(on bool) bool { return !on }
G
	rules <<'Y'
  - id: NOT-001
    name: Not answers the opposite
    function: calc.Not
    ensures: ["result != on"]
  - id: LIMIT-001
    name: a charge nobody checks stays under the limit
    function: calc.Charge
    requires: ["spent == 40", "limit == 41", "amount == 2", "on"]
    ensures: ["result >= spent", "result <= limit"]
  - id: LOOP-001
    name: a loop ends at zero
    function: calc.Loop
    ensures: ["result <= 0"]
Y
	printf 'specifications:\n  - { id: a, path: specs/a.yaml }\nproofs:\n  - { id: rules, path: proofs/rules.yaml }\n  - { id: more, path: proofs/more.yaml }\n' >proctor/manifest.yaml
	cat >proctor/proofs/more.yaml <<'Y'
proofs:
  - id: HALF-001
    name: a division never panics
    function: calc.Half
    requires: ["a == 1", "b == 0"]
    ensures: ["result <= a"]
  - id: HALF-002
    name: nothing is asked
    function: calc.Half
    requires: ["a > 0", "a < 0"]
    ensures: ["result == 0"]
Y
}
