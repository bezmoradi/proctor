#!/bin/sh
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/prove/lib.sh
project refused
code <<'G'
func Append(x []int) []int { return append(x, 1) }

func Make(n int) []int { return make([]int, n) }

func Copy(x, y []int) int { return copy(x, y) }

func Room(x []int) int { return cap(x) }

func Set(x []int) int {
	x[0] = 1
	return 0
}

func Literal() []int { return []int{1} }

func Runes(s string) (n int) {
	for range s {
		n++
	}
	return n
}

func Join(s string) string { return s + "x" }

func Before(s string) bool { return s < "x" }

func Labelled() int {
out:
	for {
		break out
	}
	return 1
}

func Nested(x [][]int) int { return len(x) }

func Array(x [3]int) int { return x[0] }

func Letters(s string) []byte { return []byte(s) }
G
{
	echo 'proofs:'
	for f in Append Make Copy Room Set Literal Runes Join Before Labelled Nested Array Letters; do
		printf '  - { id: %s, name: n, function: calc.%s, ensures: ["true"] }\n' "$f" "$f"
	done
} >proctor/proofs/rules.yaml
prove
