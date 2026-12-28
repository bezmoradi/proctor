#!/bin/sh
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/prove/lib.sh
project mutants
code <<'G'
type Account struct{ spent, limit, seen int64 }

func (a *Account) Pay(amount int64) bool {
	a.seen = 0
	if amount <= 0 || amount > a.limit-a.spent {
		return false
	}
	a.spent += amount
	return true
}

func Sum(x []int64) int64 {
	var sum int64
	for i := 0; i < len(x); i++ {
		sum += x[i]
	}
	return sum
}

func Empty(n int64) int64 {
	left := n
	for left > 0 {
		left--
	}
	return left
}

func First(x []int64) int64 {
	if len(x) == 0 {
		return -1
	}
	return x[0]
}
G
rules <<'Y'
  - id: PAY-1
    name: a payment stays under the limit
    function: calc.Account.Pay
    requires: ["a != nil", "a.limit >= a.spent", "a.limit - a.spent <= 9", "0 <= amount && amount <= 9"]
    ensures: ["after(a.spent) <= a.limit", "result || after(a.spent) == a.spent"]
    refuses: ["a.spent == 1 && a.limit == 9 && amount == 9 && after(a.spent) == 10"]
    mutants:
      - id: LIMIT
        title: the limit isn't checked
        edits: [{ file: calc/calc.go, find: " || amount > a.limit-a.spent" }]
      - id: SEEN
        title: seen isn't reset
        edits: [{ file: calc/calc.go, find: "\ta.seen = 0\n" }]
      - id: TYPE
        title: an edit that doesn't compile
        edits: [{ file: calc/calc.go, find: "a.spent += amount", replace: "a.spent += total" }]
  - id: SUM-1
    name: a sum of up to three small items is small
    function: calc.Sum
    requires: ["len(x) <= 3", "every(i, 0, len(x), 0 <= x[i] && x[i] <= 9)"]
    ensures: ["result <= 27", "len(x) > 0 || result == 0"]
    mutants:
      - id: PAST
        title: the loop reads one item too many
        edits: [{ file: calc/calc.go, find: "i < len(x)", replace: "i <= len(x)" }]
      - id: ENDLESS
        title: the loop never ends
        edits: [{ file: calc/calc.go, find: "i++", replace: "i += 0" }]
      - id: TWICE
        title: each item counts twice
        edits: [{ file: calc/calc.go, find: "sum += x[i]", replace: "sum += 2 * x[i]" }]
  - id: FIRST-1
    name: the first item, or -1
    function: calc.First
    ensures: ["len(x) == 0 || result == x[0]"]
    mutants:
      - id: SHORT
        title: an empty list isn't checked
        edits: [{ file: calc/calc.go, find: "len(x) == 0 {", replace: "len(x) == 3 {" }]
      - id: GONE
        title: the function has another name
        edits: [{ file: calc/calc.go, find: "func First", replace: "func Head" }]
  - id: EMPTY-1
    name: nothing is left at the end
    function: calc.Empty
    requires: ["n >= 0"]
    ensures: ["result == 0"]
    loops:
      - { loop: "for left > 0", keeps: ["left >= 0"], decreases: "left" }
    mutants:
      - id: LINE
        title: the loop has another line
        edits: [{ file: calc/calc.go, find: "left > 0", replace: "left > 1" }]
      - id: BODY
        title: the loop panics for one number and never ends for the others
        edits: [{ file: calc/calc.go, find: "left--\n", replace: "if n == 3 {\n\t\t\tpanic(n)\n\t\t}\n" }]
  - id: WRONG-1
    name: a proof that is broken before any edit
    function: calc.First
    ensures: ["result >= 0"]
    mutants:
      - id: ANY
        title: another value for an empty list
        edits: [{ file: calc/calc.go, find: "return -1", replace: "return -2" }]
  - { id: PLAIN-1, name: a proof without mutants, function: calc.First, ensures: ["result == result"] }
Y
cp calc/calc.go "$tmp/before"
prove --mutate
cmp calc/calc.go "$tmp/before" && echo "the working files are as they were"
