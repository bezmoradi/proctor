#!/bin/sh
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/prove/lib.sh
project needless
code <<'G'
func Charge(spent, limit, amount int64) int64 {
	if amount <= 0 || amount > limit-spent {
		return spent
	}
	return spent + amount
}

func Next(n int8) int8 { return n + 1 }

func Ratio(a, b int) int { return a / b }

func First(x []int) int { return x[0] }

func Find(x []int, t int) int {
	for i, v := range x {
		if v == t {
			return i
		}
	}
	return -1
}

func Largest(x []int) int {
	most := 0
	for _, v := range x {
		if v > most {
			most = v
		}
	}
	return most
}
G
rules <<'Y'
  - { id: SPARE-1, name: any amount is fine, function: calc.Charge, requires: ["spent >= 0", "limit >= spent", "amount <= 1000000"], ensures: ["result <= limit"] }
  - { id: SPARE-2, name: one limit is within the other, function: calc.Next, requires: ["n <= 10", "n <= 20"], ensures: ["result > n"] }
  - { id: SPARE-3, name: neither limit is needed, function: calc.Next, requires: ["n >= 0", "n <= 99"], ensures: ["result != n"] }
  - { id: SPARE-4, name: the item needn't be above zero, function: calc.First, requires: ["len(x) > 0", "x[0] > 0"], ensures: ["result == x[0]"] }
  - { id: SPARE-5, name: a list of any length, function: calc.Find, requires: ["len(x) <= 3"], ensures: ["result < len(x)"] }
  - { id: SPARE-6, name: a rule at a loop is enough for any items, function: calc.Largest, requires: ["every(i, 0, len(x), x[i] < 1000)"], ensures: ["result >= 0"], loops: [{ loop: "for _, v := range x", keeps: ["most >= 0"] }] }
  - { id: NEEDED-1, name: the parameters stay in range, function: calc.Charge, requires: ["limit >= spent"], ensures: ["result <= limit"] }
  - { id: NEEDED-2, name: only a panic needs the rule, function: calc.Ratio, requires: ["b != 0"], ensures: ["true"] }
  - { id: NEEDED-3, name: one rule guards the other, function: calc.First, requires: ["len(x) > 0", "x[0] > 0"], ensures: ["result > 0"] }
  - { id: NEEDED-4, name: a list without the item, function: calc.Find, requires: ["every(i, 0, len(x), x[i] != t)"], ensures: ["result == -1"] }
Y
prove
