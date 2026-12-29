#!/bin/sh
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/prove/lib.sh
project callers
code <<'G'
type Account struct{ Balance, Limit int }

func Half(x int) int { return x / 2 }

func Below(x int) int { return Half(x - 1) }

func Guarded(x int) int {
	if x < 1 {
		return 0
	}
	return Half(x - 1)
}

func Sign(x int) int {
	if x < 0 {
		return -1
	}
	return 1
}

func AnySign(x int) int { return Sign(x) }

func Unproven(x int) int { return x / 2 }

func Free(x int) int { return Unproven(x) }

func middle(x int) int { return Half(x) }

func Through(x int) int { return middle(x) }

func (a *Account) Take(n int) int {
	a.Balance -= n
	return a.Balance
}

func (a *Account) TakeTwice(n int) int {
	a.Take(n)
	return a.Take(n)
}

func First(x []int) int {
	if len(x) == 0 {
		return 0
	}
	return x[0]
}

func Firsts(x []int) int {
	n := 0
	for i := range x {
		n = First(x[i:])
	}
	return First(x[n&0:])
}

func Growing(n int) int {
	last := 0
	for i := 0; i < n; i++ {
		last = Half(i - 3)
	}
	return last
}

func Both(x int) int { return Half(x) + Half(x-1) }
G
rules <<'Y'
  - { id: HALF, name: n, function: calc.Half, requires: ["x >= 0"], ensures: ["result == x - result || result == x - result - 1"] }
  - { id: BELOW, name: n, function: calc.Below, requires: ["x > -100"], ensures: ["result <= x || x < 0"] }
  - { id: GUARDED, name: n, function: calc.Guarded, ensures: ["result >= 0"] }
  - { id: SIGN-LOW, name: n, function: calc.Sign, requires: ["x < 0"], ensures: ["result == -1"] }
  - { id: SIGN-HIGH, name: n, function: calc.Sign, requires: ["x >= 0"], ensures: ["result == 1"] }
  - { id: ANY-SIGN, name: n, function: calc.AnySign, ensures: ["result == 1 || result == -1"] }
  - { id: FREE, name: n, function: calc.Free, ensures: ["result <= x || x < 0"] }
  - { id: THROUGH, name: n, function: calc.Through, ensures: ["result <= x || x < 0"] }
  - { id: TAKE, name: n, function: calc.Account.Take, requires: ["a != nil", "n >= 0", "n <= a.Balance", "a.Balance <= 1000"], ensures: ["result == a.Balance - n", "after(a.Balance) == result", "after(a.Limit) == a.Limit"] }
  - { id: TAKE-TWICE, name: n, function: calc.Account.TakeTwice, requires: ["a != nil", "n >= 0", "n <= a.Balance", "a.Balance <= 1000"], ensures: ["after(a.Balance) == result", "result <= a.Balance", "after(a.Limit) == a.Limit"] }
  - { id: FIRST, name: n, function: calc.First, requires: ["len(x) > 0"], ensures: ["result == x[0]"] }
  - { id: FIRSTS, name: n, function: calc.Firsts, ensures: ["len(x) == 0 || result == x[0]"] }
  - { id: GROWING, name: n, function: calc.Growing, requires: ["n >= 0", "n <= 1000"], ensures: ["result <= n"], loops: [{ loop: "for i := 0; i < n; i++", keeps: ["i >= 0", "last <= i", "last >= -1", "i <= n"], decreases: "n - i" }] }
  - { id: BOTH, name: n, function: calc.Both, requires: ["x > -100", "x < 100"], ensures: ["result <= x || x < 1"] }
Y
prove
