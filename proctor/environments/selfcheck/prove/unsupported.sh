#!/bin/sh
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/prove/lib.sh
project unsupported
cat >calc/calc.go <<'G'
package calc

type pair struct{ n int }

var rate = 3

func Loop(a int) int {
	for i := 0; i < 3; i++ {
		a++
	}
	return a
}

func Call(a int) int { return Loop(a) }

func Branch(a int) int {
	if a == 77 {
		for {
		}
	}
	return a
}

func Float(a int) int {
	f := 1.5
	_ = f
	return a
}

func Text(a int) int {
	s := "x"
	_ = s
	return a
}

func Ranges(a int) int {
	for range a {
	}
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
	s := []int{a}
	return s[0]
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

func Switch(a int) int {
	switch a {
	case 1:
		break
	}
	return a
}

func Builtin(a int) int { return min(a, 1) }

func PanicCall(a int) int {
	if a > 0 {
		panic(Loop(a))
	}
	return a
}

func DeadCode(a int) int {
	return a
	for {
	}
}

func FloatParameter(a float64) int { return 1 }

func TextResult(a int) string { return "x" }

func Two(a int) (int, []int) { return a, nil }

func Nothing(a int) {}

func Many(a ...int) int { return 1 }

func Generic[T int | int8](a T) T { return a }

func Outside(a int) int

func Clash(result int) int { return result }

func Order(a, b, n int) int {
	a, b = a<<n, a/b
	return a - b
}

//line other.go:1000
func Renumbered(a int) int { return Loop(a) }
G
printf '' >calc/calc.s
{
	echo 'proofs:'
	for f in Loop Call Branch Float Text Ranges Strange Struct Pointer Map Slice Goto Defer Closure Global SetGlobal Switch Builtin PanicCall DeadCode FloatParameter TextResult Two Nothing Many Generic Outside Clash Order Renumbered; do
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
