#!/bin/sh
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/prove/lib.sh
project lines
code <<'G'
func Climb(n int) int {
	at := 0
	for at < n {
		at += 2
	}
	return at
}

func Twice(n int) (a, b int) {
	for i := range n {
		a += i - i + 1
	}
	for i := range n {
		b += i - i + 2
	}
	return a, b
}

func Two(n int) (a int) {
	for range n {
		a++
	}
	for a > 0 {
		a--
	}
	return a
}

func None(n int) int { return n }

func Outer(n int) int { return Climb(n) }
G
{
	proof() {
		printf '  - { id: %s, name: %s, function: calc.%s, requires: ["0 <= n && n <= 1000"], ensures: ["true"], loops: [%s] }\n' "$@"
	}
	proof RENAMED 'a line the function no longer has' Climb '{ loop: "for at <= n", keeps: ["at >= 0"] }'
	proof OTHERS 'a function with other loops' Two '{ loop: "for", keeps: ["a >= 0"] }'
	proof NONE 'a function without a loop' None '{ loop: "for at < n", keeps: ["n >= 0"] }'
	proof CALLED 'a loop in a called function' Outer '{ loop: "for at < n", keeps: ["at >= 0"] }'
	proof ONE 'one entry for two loops' Twice '{ loop: "for i := range n", keeps: ["a >= 0"] }'
	proof THREE 'three entries for two loops' Twice '{ loop: "for i := range n", keeps: ["a >= 0"] }, { loop: "for i := range n", keeps: ["b >= 0"] }, { loop: "for  i := range n", keeps: ["b >= 0"] }'
	proof NAME 'a rule that names nothing' Climb '{ loop: "for at < n", keeps: ["at >= 0", "k < 3"] }'
	proof AFTER 'a rule about what the function leaves' Climb '{ loop: "for at < n", keeps: ["result >= 0"] }'
	proof KIND 'decreases is a number' Climb '{ loop: "for at < n", decreases: "at < n" }'
	proof SPACES 'white space in the line does not count' Climb '{ loop: "  for at<n ", keeps: ["at >= 0"], decreases: n - at }'
	cat <<'Y'
  - id: BOTH
    name: an entry for each of two loops with one line
    function: calc.Twice
    requires: ["0 <= n && n <= 1000"]
    ensures: ["a == n", "b == 2 * n"]
    loops:
      - { loop: "for i := range n", keeps: ["a == i"] }
      - { loop: "for i := range n", keeps: ["b == 2 * i"] }
Y
} | rules
prove
