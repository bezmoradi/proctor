#!/bin/sh
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/prove/lib.sh
project constants
{
	printf 'const long = "%s"\n\n' "$(printf 'word %.0s' 1 2 3 4 5 6 7 8 9 10 11 12 13 14 15 16 17 18 19 20 21 22 23 24 25 26 27 28 29 30)"
	cat <<'G'
func Named(name string) string { return long + name }

func Zeros(x []int) []int { return append(make([]int, 300), x...) }

func Huge(x []int) []int { return make([]int, 100000) }

func Partly(x int) []int {
	if x > 3 {
		return make([]int, 100000)
	}
	return make([]int, 3)
}

func Counted(n, m, k int) int {
	i := 0
	for i < n {
		i++
	}
	return i + m - m + k - k
}
G
} | code
rules <<'Y'
  - { id: NAMED-1, name: a name behind a long text, function: calc.Named, ensures: ["len(result) == 150 + len(name)", "result[0] == 119"] }
  - { id: NAMED-2, name: a name behind a longer text, function: calc.Named, ensures: ["len(result) == 151 + len(name)"] }
  - { id: ZEROS-1, name: a list behind 300 zeros, function: calc.Zeros, ensures: ["len(result) == 300 + len(x)"] }
  - { id: HUGE-1, name: a list too long to write for one input, function: calc.Huge, ensures: ["len(result) == 100000"] }
  - { id: PARTLY-1, name: a list too long to write for some inputs, function: calc.Partly, ensures: ["len(result) >= 3"] }
  - { id: COUNTED-1, name: thousands of turns for every input, function: calc.Counted, requires: ["n >= 3000", "n <= 4000"], ensures: ["result == n"], loops: [{ loop: "for i < n", keeps: ["0 <= i && i <= n"], decreases: "n - i" }] }
Y
prove
