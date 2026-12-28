#!/bin/sh
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/prove/lib.sh
project another
code <<'G'
import "errors"

func Charge(spent, limit, amount int64) int64 {
	if amount <= 0 || amount > limit-spent {
		return spent
	}
	return spent + amount
}

type Account struct{ spent, limit, seen int64 }

func (a *Account) Pay(amount int64) error {
	a.seen = 0
	if amount < 0 || amount > a.limit-a.spent {
		return errors.New("over the limit")
	}
	a.spent += amount
	return nil
}

func Sort(x []int) {
	for i := range x {
		for j := i; j > 0 && x[j] < x[j-1]; j-- {
			x[j], x[j-1] = x[j-1], x[j]
		}
	}
}

func Max(a, b int64) int64 {
	if a > b {
		return a
	}
	return b
}

func Digits(s string) string { return s }

func Even(n int) (half int, ok bool) { return n / 2, n%2 == 0 }

func Sorted(x []int) []int {
	out := append([]int(nil), x...)
	Sort(out)
	return out
}

func Copy(x []int) []int { return append([]int(nil), x...) }
G
every_rule <<'Y'
  - { id: LOOSE-1, name: a charge under the limit, function: calc.Charge, requires: ["0 <= spent && spent <= limit"], ensures: ["result <= limit"] }
  - { id: LOOSE-2, name: a payment stays under the limit, function: calc.Account.Pay, requires: ["a != nil", "a.limit >= a.spent"], ensures: ["after(a.spent) <= a.limit"] }
  - { id: LOOSE-3, name: sorted items can still be other items, function: calc.Sort, requires: ["len(x) <= 3"], ensures: ["sorted(after(x))"] }
  - { id: LOOSE-4, name: the same length isn't the same text, function: calc.Digits, requires: ["len(s) <= 4"], ensures: ["len(result) == len(s)"] }
  - { id: LOOSE-5, name: only odd numbers may go wrong, function: calc.Even, ensures: ["ok == (n - 2 * half == 0)", "ok || 2 * half < n || n < 0"] }
  - { id: TIGHT-1, name: the larger of two, function: calc.Max, ensures: ["result >= a && result >= b", "result == a || result == b"] }
  - { id: TIGHT-2, name: the items come sorted, function: calc.Sort, requires: ["len(x) <= 3"], ensures: ["sorted(after(x))", "sameItems(x, after(x))"] }
  - { id: TIGHT-3, name: a copy of the list, function: calc.Copy, requires: ["len(x) <= 3"], ensures: ["len(result) == len(x)", "every(i, 0, len(x), result[i] == x[i])"] }
  - { id: TIGHT-4, name: a sorted copy, function: calc.Sorted, requires: ["len(x) <= 2"], ensures: ["len(result) == len(x)", "sorted(result)", "sameItems(x, result)"] }
  - { id: LOOSE-6, name: the list may be any length, function: calc.Sorted, requires: ["len(x) == 1"], ensures: ["len(result) != 1 || result[0] == x[0]"] }
  - { id: LOOSE-7, name: a text with the mark of a comment, function: calc.Digits, requires: ["s == \"//*\""], ensures: ["len(result) == 3"] }
  - { id: NONE-1, name: it never panics, function: calc.Even, ensures: ["true"] }
  - { id: HARD-1, name: a sorted copy told by counts, function: calc.Sorted, requires: ["len(x) <= 1"], ensures: ["sorted(result)", "every(i, 0, len(x), count(result, x[i]) == count(x, x[i]))", "every(i, 0, len(result), count(x, result[i]) == count(result, result[i]))"] }
  - { id: BROKEN-1, name: a wrong rule, function: calc.Max, ensures: ["result > a"] }
Y
for id in LOOSE-1 LOOSE-2 LOOSE-3 LOOSE-4 LOOSE-5 TIGHT-1 TIGHT-2 TIGHT-3 TIGHT-4 LOOSE-6 LOOSE-7 NONE-1 HARD-1 BROKEN-1; do
	in_share || continue
	echo "== $id"
	prove --another-result "$id"
done
case $share in 1/*)
	echo "== usage"
	prove --another-result LOOSE-9
	prove --another-result ''
	prove --another-result LOOSE-1 --mutate
	echo "== json"
	proctor prove --another-result LOOSE-2 --json 2>/dev/null | sed -n '/"another_result": {/,$p'
	proctor prove --another-result TIGHT-1 --json 2>/dev/null | sed -n '/"another_result": {/,$p'
	;;
esac
