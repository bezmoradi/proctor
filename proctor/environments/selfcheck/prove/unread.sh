#!/bin/sh
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/prove/lib.sh
project unread
code <<'G'
type reader interface{ Read() int }

type three struct{}

func (three) Read() int { return 3 }

type inner struct{ n int }

type outer struct {
	inner *inner
	names map[string]int
	run   func(int) int
	from  reader
	row   [3]int
	errs  [2]error
}

var twice = func(a int) int { return 2 * a }

func between(a, b int) func(int) bool { return func(r int) bool { return a <= r && r <= b } }

func same[T int | int8](a T) T { return a }

func Returned(a int) bool { return between(1, 2)(a) }

func Variable(a int) int { return twice(a) }

func Field(o *outer) int { return o.run(1) }

func Interface(o *outer) int { return o.from.Read() }

func Generic(a int) int { return same[int](a) }

func InMap(o *outer) int { return o.names["a"] }

func InArray(o *outer) bool { return o.errs[1] == nil }

func OfArray(o *outer) []int { return o.row[:2] }

func Behind(o *outer) int { return o.inner.n }

func Method(a int) int {
	f := three{}.Read
	return a + f()
}
G
{
	for f in Returned Variable Field Interface Generic InMap InArray OfArray Behind Method; do
		printf '  - { id: %s, name: n, function: calc.%s, ensures: ["true"] }\n' "$f" "$f"
	done
} | rules
prove
