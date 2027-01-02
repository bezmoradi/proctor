#!/bin/sh
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/prove/lib.sh
project unsupported
cat >calc/calc.go <<'G'
package calc

type pair struct{ n int }

var rate = 3

func Call(a int) int { return Map(a) }

func Branch(a int) int {
	if a == 77 {
		_ = map[int]int{}
	}
	return a
}

func Float(a int) int {
	f := 1.5
	_ = f
	return a
}

func Strange(a uintptr) int { return 1 }

func Struct(a int) int {
	p := &pair{a}
	return p.n
}

func Pointer(a int) int {
	p := &a
	return *p
}

func Map(a int) int {
	m := map[int]int{}
	return m[a]
}

func Slice(a int) int {
	s := [1]error{}
	if s[0] != nil {
		return 0
	}
	return a
}

func Goto(a int) int {
	goto end
end:
	return a
}

func Defer(a int) (r int) {
	defer func() { r = 0 }()
	return a
}

func Closure(a int) int {
	f := func() {}
	f()
	return a
}

func Global(a int) int { return a + rate }

func SetGlobal(a int) int {
	rate = a
	return a
}

func Builtin(a, b string) string { return min(a, b) }

func PanicCall(a int) int {
	if a > 0 {
		panic(Map(a))
	}
	return a
}

func DeadCode(a int) int {
	return a
	_ = map[int]int{}
	return a
}

func FloatParameter(a float64) int { return 1 }

func FloatResult(a int) float64 { return 1 }

func Two(a int) (int, map[int]int) { return a, nil }

func Nothing(a int) {}

func Many(a ...int) int { return 1 }

func Generic[T int | int8](a T) T { return a }

func Outside(a int) int

func Clash(result int) int { return result }

func Order(a, b, n int) int {
	a, b = a<<n, a/b
	return a - b
}

func Boom(c bool) bool {
	if c {
		panic("boom")
	}
	return c
}

func Late(a, b int, c bool) (int, bool) { return a / b, Boom(c) }

//line other.go:1000
func Renumbered(a int) int { return Map(a) }
G
printf '' >calc/calc.s
{
	echo 'proofs:'
	for f in Call Branch Float Strange Struct Pointer Map Slice Goto Defer Closure Global SetGlobal Builtin PanicCall DeadCode FloatParameter FloatResult Two Nothing Many Generic Outside Clash Order Late Renumbered; do
		printf '  - { id: %s, name: n, function: calc.%s, ensures: ["true"] }\n' "$f" "$f"
	done
} >proctor/proofs/rules.yaml
prove
mkdir wrong
printf 'package wrong\n\nfunc Bad(a int) int { return a + "x" }\n' >wrong/wrong.go
rules <<'Y'
  - { id: WRONG, name: a package that doesn't compile, function: wrong.Bad, ensures: ["true"] }
Y
prove
