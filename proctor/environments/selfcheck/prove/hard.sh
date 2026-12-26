#!/bin/sh
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/prove/lib.sh
project hard
code <<'G'
func Bytes(words []string) (n int) {
	for _, w := range words {
		n += len(w)
	}
	return n
}

func Steps(x []int8) (at int) {
	for range x {
		at += 2
	}
	return at
}

func Pick(a, b uint64) uint64 {
	if a > 1 && b > 1 && a <= 4294967295 && b <= 4294967295 && a*b == 4611686018427387847 {
		return 1
	}
	return 0
}
G
rules <<'Y'
  - id: FOLLOWED-1
    name: every turn is followed, and the question needs more steps than Proctor gives it
    function: calc.Bytes
    requires: ["len(words) == 1", "len(words[0]) > 9", "every(k, 0, len(words[0]) - 1, words[0][k] <= words[0][k + 1])"]
    ensures: ["words[0][0] <= words[0][9]"]
  - id: KEPT-1
    name: a rule that a turn alone does not keep, for lists too long to show
    function: calc.Steps
    requires: ["len(x) > 9", "every(k, 0, len(x), x[k] >= 0)"]
    ensures: ["at != 7"]
    loops: [{ loop: "for range x", keeps: ["at != 7"] }]
  - id: COMPARED-1
    name: which input takes a branch is too hard
    function: calc.Pick
    ensures: ["result <= 1"]
Y
prove
