#!/bin/sh
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/prove/lib.sh
project changes
code <<'G'
import "errors"

type Account struct {
	Spent, limit int
	Seen         map[string]bool
	rate         float64
	lines        []int
}

func (a *Account) Reset() {
	a.Spent = 0
	a.Seen = nil
}

func (a *Account) Pay(n int) error {
	if n > a.limit {
		a.limit = 0
		return errors.New("too much")
	}
	a.Spent = n
	return nil
}

func (a *Account) Clean() { *a = Account{} }

func (a *Account) Peek() int { return a.Spent }

func (a *Account) wipe() { a.Seen = nil }

func (a *Account) Through() int {
	a.wipe()
	return a.limit
}

func (a *Account) Mark() {
	if len(a.lines) > 0 {
		a.lines[0] = 7
	}
}

func Local(n int) int {
	a := Account{Spent: n}
	a.Seen = nil
	a.limit = 3
	return a.Spent
}

type row struct {
	n    int
	tags map[string]bool
}

func Swap(r []row) { r[0], r[1] = r[1], r[0] }

func Drop(r []row) { r[0].tags = nil }

func Rows(n int) []row { return []row{{n: n}} }

func Opened(n int) Account { return Account{Spent: n} }
G
rules <<'Y'
  - { id: RESET, name: a map is wiped too, function: calc.Account.Reset, requires: ["a != nil"], ensures: ["after(a.Spent) == 0"] }
  - { id: PAY, name: a refusal that changes the limit, function: calc.Account.Pay, requires: ["a != nil"], ensures: ["result != nil || after(a.Spent) == n"] }
  - { id: PAY-2, name: another proof names the field, function: calc.Account.Pay, requires: ["a != nil", "n <= a.limit"], ensures: ["result == nil && after(a.Spent) == n"] }
  - { id: CLEAN, name: a whole struct, function: calc.Account.Clean, requires: ["a != nil"], ensures: ["after(a.Spent) == 0"] }
  - { id: PEEK, name: nothing changes, function: calc.Account.Peek, requires: ["a != nil"], ensures: ["result == a.Spent"] }
  - { id: THROUGH, name: a function it calls sets a field, function: calc.Account.Through, requires: ["a != nil"], ensures: ["result == a.limit"] }
  - { id: MARK, name: an item of a list in the struct, function: calc.Account.Mark, requires: ["a != nil"], ensures: ["after(a.Spent) == a.Spent"] }
  - { id: LOCAL, name: a struct of its own, function: calc.Local, ensures: ["result == n"] }
  - { id: SWAP, name: fields move with their item, function: calc.Swap, requires: ["len(r) > 1"], ensures: ["after(r)[0].n == r[1].n"] }
  - { id: DROP, name: one field of an item, function: calc.Drop, requires: ["len(r) > 0"], ensures: ["after(r)[0].n == r[0].n"] }
  - { id: ROWS, name: a result with a field no rule can read, function: calc.Rows, ensures: ["len(result) == 1 && result[0].n == n"] }
  - { id: OPENED, name: a struct as a result, function: calc.Opened, ensures: ["result.Spent == n && result.limit == 0 && len(result.lines) == 0"] }
Y
proctor prove 2>&1 | grep -vE "^  compared|^(int and uint|$)"
for id in RESET CLEAN PEEK SWAP ROWS OPENED; do
	echo "== $id"
	proctor prove --another-result "$id" | sed -n '/another result/,/^$/p'
done
proctor prove --another-result ROWS --json 2>/dev/null | sed -n '/"another_result": {/,/^      }/p'
echo "== fields a rule can't read"
for rule in 'after(a.Seen) == nil' 'after(a.rate) == 0' 'a.Seen == nil' 'after(a) == 0'; do
	rules <<Y
  - { id: READ, name: n, function: calc.Account.Reset, requires: ["a != nil"], ensures: ["$rule"] }
Y
	prove | grep PRF
done
