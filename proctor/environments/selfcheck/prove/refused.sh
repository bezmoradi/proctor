#!/bin/sh
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/prove/lib.sh
project refused
code <<G
const long = "$(printf '%01025d' 0)"

func Runes(s string) (n int) {
	for range s {
		n++
	}
	return n
}

func Before(s string) bool { return s < "x" }

func Labelled() int {
out:
	for {
		break out
	}
	return 1
}

func Nested(x [][]error) int { return len(x) }

func Array(x [3]error) bool { return x[0] == nil }

func Errors(x []error) int { return len(x) }

func Pointers(x []*point) int { return len(x) }

func Weightless(x []struct{}) int { return len(x) }

func MakeNested(n int) int { return len(make([][]error, n)) }

func Item(x []int) int {
	p := &x[0]
	return *p
}

func ToRunes(s string) int { return len([]rune(s)) }

func FromRune(r rune) string { return string(r) }

func Into(x, y []int) {
	for _, x[0] = range y {
	}
}

func Many() []int { return []int{256: 1} }

func Long(s string) string { return s + long }

func write(x []int) int {
	x[0] = 1
	return 0
}

func ReadFirst(x []int) int { return x[0] + write(x) }

func ReadAppend(x []int) int { return x[0] + len(append(x[:0], 1)) }

type point struct{ X, Y int }

type spot point

type square struct {
	Size int
	At   point
}

func Put(p *point, x []point) int {
	p.X = 5
	return x[0].X
}

func PutIn(x []square, p *point) int {
	p.X = 5
	return x[0].At.X
}

func PutAs(p *point, x []spot) int {
	p.X = 5
	return x[0].X
}

func (p *point) PutOwn(x []point) int {
	p.X = 5
	return x[0].X
}
G
{
	echo 'proofs:'
	for f in Runes Before Labelled Nested Array Errors Pointers Weightless MakeNested Item ToRunes FromRune Into Many Long ReadFirst ReadAppend Put PutIn PutAs point.PutOwn; do
		printf '  - { id: %s, name: n, function: calc.%s, ensures: ["true"] }\n' "$f" "$f"
	done
} >proctor/proofs/rules.yaml
prove
