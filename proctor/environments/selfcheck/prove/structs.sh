#!/bin/sh
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/prove/lib.sh
project structs
mkdir -p calc/money
cat >calc/money/money.go <<'G'
package money

type Purse struct {
	Coins  int8
	locked bool
}

func Open(p Purse) Purse {
	p.locked = false
	return p
}
G
code <<'G'
import "example.invalid/calc/calc/money"

type limits struct {
	low, high int8
}

type account struct {
	limits
	owner float64
	spent int8
	_     int8
	inner struct{ closed bool }
}

func Charge(a account, amount int8) (after account, ok bool) {
	after = a
	if a.inner.closed || amount < 0 || a.spent > a.high-amount || a.high < 0 {
		return after, false
	}
	after.spent += amount
	return after, true
}

func Copy(a limits) int8 {
	b := a
	b.low = 1
	return a.low
}

func Turned(a limits) limits {
	a = limits{a.high, a.low}
	return a
}

func Partly(n int8) limits { return limits{high: n} }

func Same(a, b limits) bool { return a == b }

func Nested(a account) int8 {
	a.limits = limits{low: 3}
	a.limits.high--
	return a.low + a.limits.high
}

func Opened(p money.Purse) money.Purse { return money.Open(p) }

func SameOwner(a, b account) bool { return a == b }

func Named(a account) bool { return a.owner == 1.5 }

func List(a int8) int8 {
	b := [2]error{}
	if b[0] != nil {
		return 0
	}
	return a
}
G
rules <<'Y'
  - { id: CHARGE-1, name: a charge stays under the limit of the embedded struct, function: calc.Charge, requires: ["a.spent <= a.high"], ensures: ["after.spent <= after.high", "ok || after.spent == a.spent", "!ok || after.spent == a.spent + amount", "after.limits.low == a.low", "!ok || !a.inner.closed"] }
  - { id: CHARGE-2, name: the amount is left out, function: calc.Charge, requires: ["a.low == 0", "a.high == 9", "a.spent == 2", "!a.inner.closed", "amount == 3"], ensures: ["after.spent == a.spent"] }
  - { id: COPY-1, name: a field written to a copy leaves the first one alone, function: calc.Copy, ensures: ["result == a.low"] }
  - { id: COPY-2, name: a field written to a copy changes the first one, function: calc.Copy, requires: ["a.low == 5", "a.high == 6"], ensures: ["result == 1"] }
  - { id: TURNED-1, name: a literal is read before it is set, function: calc.Turned, ensures: ["result.low == a.high", "result.high == a.low"] }
  - { id: PARTLY-1, name: a field left out is zero, function: calc.Partly, ensures: ["result.low == 0", "result.high == n"] }
  - { id: SAME-1, name: structs are equal when each field is, function: calc.Same, ensures: ["result == (a.low == b.low && a.high == b.high)"] }
  - { id: SAME-2, name: structs are equal when one field is, function: calc.Same, requires: ["a.low == 1", "b.low == 1", "a.high == 2", "b.high == 3"], ensures: ["result"] }
  - { id: NESTED-1, name: a field of an embedded struct has two names, function: calc.Nested, ensures: ["result == 2"] }
  - { id: OPENED-1, name: an unexported field of another package counts, function: calc.Opened, ensures: ["result.Coins == p.Coins", "!result.locked"] }
  - { id: OPENED-2, name: an unexported field of another package is kept, function: calc.Opened, requires: ["p.Coins == 0", "p.locked"], ensures: ["result.locked == p.locked"] }
  - { id: OWNER, name: structs with a fraction can't be compared, function: calc.SameOwner, ensures: ["true"] }
  - { id: NAMED, name: a fraction can't be read, function: calc.Named, ensures: ["true"] }
  - { id: LIST, name: an array of errors isn't translated, function: calc.List, ensures: ["true"] }
  - { id: WHOLE-1, name: a rule on a whole struct, function: calc.Copy, ensures: ["a == a"] }
  - { id: OWNER-1, name: a rule on a fraction, function: calc.Charge, ensures: ["a.owner == after.owner"] }
  - { id: GONE-1, name: a rule on a field that isn't there, function: calc.Copy, ensures: ["a.middle == 0"] }
Y
prove
