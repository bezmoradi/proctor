#!/bin/sh
. proctor/environments/selfcheck/prove/lib.sh
project climbing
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
state() { sed -E '/may never reach/ { s/ = -?[0-9]+/ = N/g; s/ = (nil|\[[^]]*\])( \([^)]*\))?/ = LIST/g; }'; }
