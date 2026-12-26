#!/bin/sh
. proctor/environments/selfcheck/prove/planting.sh
project differs
code <<'G'
func Same(a int8) int8 { return a }

func Wide(a int64) int64 { return a }

func Path(a int64) int64 {
	if a*3 == 21000300 {
		return a - 7000000
	}
	return 1
}

func Div(a, b int8) int8 {
	if b == 0 {
		return 0
	}
	return a / b
}

func Bare(a int8) int8 { return 100 / a }

func Shift(a int8) int8 { return 1 << a }

func Stop(a int8) int8 {
	if a == 7 {
		panic("seven")
	}
	return a
}
G
planting
