#!/bin/sh
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/prove/lib.sh
project unkept
code <<'G'
func Climb(n int) int {
	at := 0
	for at < n {
		at += 2
	}
	return at
}

func Divide(n int) (out int) {
	at := 0
	for at < n {
		out = 100 / (at - 7)
		at += 2
	}
	return out
}

func Stuck(n int) int {
	at := n
	for at > 0 {
		if at != 3 {
			at--
		}
	}
	return at
}

func Forever(n int) int {
	for n == n {
	}
	return n
}

func Total(x []int) (total int) {
	for _, v := range x {
		total += v
	}
	return total
}

func Find(x []int, t int) int {
	lo, hi := 0, len(x)
	for lo < hi {
		mid := lo + (hi-lo)/2
		if x[mid] == t {
			return mid
		}
		if x[mid] < t {
			lo = mid + 1
		} else {
			hi = mid
		}
	}
	return -1
}
G
climb() {
	printf '  - { id: %s, name: "%s", function: calc.Climb, requires: ["%s"], ensures: ["%s"], loops: [{ loop: "for at < n", %s }] }\n' "$@"
}
turns() { sed -E '/, turns = /s/turns = [0-9]+/turns = N/'; }
state() { sed -E '/may never reach/ { s/ = -?[0-9]+/ = N/g; s/ = (nil|\[[^]]*\])( \([^)]*\))?/ = LIST/g; }'; }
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
