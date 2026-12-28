#!/bin/sh
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/prove/lib.sh
project refuses
code <<'G'
import "errors"

func Charge(spent, limit, amount int64) int64 {
	if amount <= 0 || amount > limit-spent {
		return spent
	}
	return spent + amount
}

func Find(x []int, t int) int {
	for i, v := range x {
		if v == t {
			return i
		}
	}
	return -1
}

func Sort(x []int) {
	for i := range x {
		for j := i; j > 0 && x[j] < x[j-1]; j-- {
			x[j], x[j-1] = x[j-1], x[j]
		}
	}
}

func Digits(s string) string { return s }

type Account struct{ spent, limit int64 }

func (a *Account) Pay(amount int64) error {
	if amount < 0 || amount > a.limit-a.spent {
		return errors.New("over the limit")
	}
	a.spent += amount
	return nil
}
G
rules <<'Y'
  - { id: KEPT-1, name: the rules refuse the wrong charge, function: calc.Charge, requires: ["spent <= limit"], ensures: ["result <= limit"], refuses: ["limit == 41 && spent == 40 && amount == 5 && result == 45"] }
  - { id: KEPT-2, name: the item found is the one looked for, function: calc.Find, ensures: ["result == -1 || 0 <= result && result < len(x) && x[result] == t"], refuses: ["len(x) == 2 && result == 2", "len(x) > 0 && x[0] != t && result == 0"] }
  - { id: KEPT-3, name: a rule that can't be read for a result refuses it, function: calc.Find, requires: ["len(x) <= 3"], ensures: ["result < len(x)", "every(i, 0, result, x[i] != t)"], refuses: ["result > len(x)"] }
  - { id: LOOSE-1, name: the rule lets a wrong charge pass, function: calc.Charge, requires: ["spent <= limit"], ensures: ["result <= limit"], refuses: ["limit == 41 && spent == 40 && amount == 5 && result == 45", "limit == 9 && spent == 4 && amount == 5 && result == 3"] }
  - { id: LOOSE-2, name: the rule lets any place pass, function: calc.Find, ensures: ["result < len(x)"], refuses: ["len(x) == 2 && x[0] != t && result == 0"] }
  - { id: LOOSE-3, name: sorted items can still be other items, function: calc.Sort, requires: ["len(x) <= 3"], ensures: ["sorted(after(x))"], refuses: ["len(x) == 2 && x[0] == 5 && x[1] == 3 && after(x)[0] == 5 && after(x)[1] == 5"] }
  - { id: LOOSE-4, name: the same length isn't the same text, function: calc.Digits, ensures: ["len(result) == len(s)"], refuses: ["s == \"12\" && result == \"21\""] }
  - { id: LOOSE-5, name: an error may come with a charge, function: calc.Account.Pay, requires: ["a != nil", "a.spent >= 0", "a.limit >= a.spent"], ensures: ["after(a.spent) <= a.limit"], refuses: ["a.spent == 1 && a.limit == 9 && amount == 2 && result != nil"] }
  - { id: LOOSE-6, name: a list too long to look at one by one, function: calc.Find, ensures: ["result < len(x)"], refuses: ["len(x) == 40 && result == 39 && x[39] != t"] }
  - { id: WRONG-1, name: requires leaves the entry out, function: calc.Charge, requires: ["spent <= limit"], ensures: ["result <= limit"], refuses: ["limit == 3 && spent == 4 && result == 5"] }
  - { id: WRONG-2, name: the entry is what the function returns, function: calc.Charge, requires: ["spent <= limit"], ensures: ["result <= limit"], refuses: ["limit == 41 && spent == 40 && amount == 5 && result == 40"] }
  - { id: WRONG-3, name: the entry reads an item that may be missing, function: calc.Find, ensures: ["result < len(x)"], refuses: ["x[0] == t && result == 1"] }
  - { id: WRONG-4, name: the entry names nothing the function has, function: calc.Charge, ensures: ["result <= limit || limit < spent"], refuses: ["total == 5"] }
  - { id: BROKEN-1, name: a broken rule comes first, function: calc.Charge, requires: ["spent <= limit"], ensures: ["result < limit"], refuses: ["limit == 3 && spent == 2 && result == 9"] }
Y
prove
proctor validate | grep -o 'proofs\.refuses' | sort -u
every_rule <<'Y'
  - { id: EMPTY-1, name: no entry, function: calc.Find, ensures: ["result < len(x)"], refuses: [] }
  - { id: EMPTY-2, name: an entry without a rule, function: calc.Find, ensures: ["result < len(x)"], refuses: ["result == 9", " "] }
Y
prove
