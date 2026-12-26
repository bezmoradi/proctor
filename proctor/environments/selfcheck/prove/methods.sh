#!/bin/sh
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/prove/lib.sh
project methods
code <<'G'
type Cents int8

func (c Cents) Half() Cents { return c / 2 }

type Account struct {
	limit, spent int8
}

func (a Account) Left() int8 { return a.limit - a.spent }

func (a Account) Forget() int8 {
	a.spent = 0
	return a.spent
}

func Peek(a Account) int8 {
	gone := a.Forget()
	return a.spent + gone
}

func (a *Account) Charge(amount int8) bool {
	if amount < 0 || a.spent < 0 || a.Left() < amount {
		return false
	}
	a.spent += amount
	return true
}

func (a *Account) Reset() { a.spent = 0 }

func (a *Account) Known() bool { return a != nil }

func (a *Account) Settle(paid bool) int8 {
	if paid {
		a.spent = 0
	}
	return a.spent
}

type Shop struct {
	Account
	sales int8
}

func (s *Shop) Sell(price int8) {
	if s.Charge(price) {
		s.sales++
	}
}

func Buy(limit, price int8) (left int8, ok bool) {
	a := Account{limit: limit}
	b := a
	ok = a.Charge(price)
	b.Reset()
	return a.Left() + b.spent, ok
}

func fill(a *Account, n int8) { *a = Account{n, n} }

func Filled(n int8) int8 {
	var a Account
	fill(&a, n)
	return a.spent
}

func Open(a Account) int8 { return a.spent + count(&a) }

func count(a *Account) int8 {
	a.spent++
	return a.spent
}

func Opened(a Account) int8 { return Open(Account{spent: a.Forget()}) }

func (a *Account) Touch() {}

func Move(from, to *Account) { to.spent = from.spent }

func Keep(a Account) int8 {
	p := &a
	return p.spent
}

type counter interface{ Left() int8 }

func Through(c counter) int8 { return c.Left() }

func Held(a Account) int8 {
	f := a.Left
	return f()
}
G
rules <<'Y'
  - { id: HALF-1, name: a method of a number, function: calc.Cents.Half, ensures: ["result * 2 - c <= 1", "c - result * 2 <= 1"] }
  - { id: LEFT-1, name: the receiver has its own name, function: calc.Account.Left, requires: ["a.limit >= a.spent", "a.spent >= 0"], ensures: ["result == a.limit - a.spent"] }
  - { id: LEFT-2, name: what is left is the limit, function: calc.Account.Left, requires: ["a.limit == 9", "a.spent == 2"], ensures: ["result == a.limit"] }
  - { id: CHARGE-1, name: a charge changes what the pointer points to, function: calc.Account.Charge, requires: ["a != nil", "a.limit >= 0"], ensures: ["after(a.limit) == a.limit", "!result || after(a.spent) == a.spent + amount", "result || after(a.spent) == a.spent", "!result || after(a.spent) <= a.limit"] }
  - { id: CHARGE-2, name: a charge changes nothing, function: calc.Account.Charge, requires: ["a != nil", "a.limit == 9", "a.spent == 2", "amount == 3"], ensures: ["after(a.spent) == a.spent"] }
  - { id: CHARGE-3, name: a nil receiver panics, function: calc.Account.Charge, requires: ["a == nil", "amount == 3"], ensures: ["true"] }
  - { id: KNOWN-1, name: a nil receiver can be told, function: calc.Account.Known, ensures: ["result == (a != nil)"] }
  - { id: FORGET-1, name: a value receiver is a copy, function: calc.Account.Forget, ensures: ["result == 0"] }
  - { id: PEEK-1, name: a method with a value receiver leaves its caller's struct alone, function: calc.Peek, ensures: ["result == a.spent"] }
  - { id: SETTLE-1, name: a field read in one branch says nothing about the other, function: calc.Account.Settle, requires: ["a == nil", "!paid"], ensures: ["true"] }
  - { id: SELL-1, name: a promoted method changes the embedded struct, function: calc.Shop.Sell, requires: ["s != nil", "s.spent == 0", "s.limit == 5"], ensures: ["after(s.sales) == s.sales || after(s.Account.spent) == price", "price <= 5 || after(s.spent) == 0"] }
  - { id: BUY-1, name: a copy isn't changed through a pointer to the first one, function: calc.Buy, requires: ["limit >= 0"], ensures: ["ok == (price >= 0 && price <= limit)", "!ok || left == limit - price", "ok || left == limit"] }
  - { id: BUY-2, name: the charge is forgotten, function: calc.Buy, requires: ["limit == 9", "price == 3"], ensures: ["left == limit"] }
  - { id: FILLED-1, name: a struct is set through a pointer, function: calc.Filled, ensures: ["result == n"] }
  - { id: OPEN, name: Go leaves open whether the field is read first, function: calc.Open, ensures: ["true"] }
  - { id: OPENED, name: the same in a called function, function: calc.Opened, ensures: ["true"] }
  - { id: TOUCH, name: a method that gives nothing on nil, function: calc.Account.Touch, requires: ["a == nil"], ensures: ["a != nil"] }
  - { id: MOVE, name: two pointers could be one, function: calc.Move, ensures: ["true"] }
  - { id: KEEP, name: a pointer in a variable, function: calc.Keep, ensures: ["true"] }
  - { id: THROUGH, name: a method of an interface, function: calc.Through, ensures: ["true"] }
  - { id: HELD, name: a method in a variable, function: calc.Held, ensures: ["true"] }
  - { id: GONE-1, name: a method that isn't there, function: calc.Account.Missing, ensures: ["true"] }
  - { id: GONE-2, name: a promoted method, function: calc.Shop.Charge, ensures: ["true"] }
  - { id: GONE-3, name: a type that isn't there, function: calc.Wallet.Charge, ensures: ["true"] }
Y
prove
