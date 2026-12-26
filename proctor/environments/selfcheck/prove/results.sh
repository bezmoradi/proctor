#!/bin/sh
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/prove/lib.sh
project results
code <<'G'
func Divide(a, b int8) (int8, int8) {
	return a / b, a % b
}

func Split(total, share int8) (kept, given int8, whole bool) {
	kept = total
	if share < 0 || share > total {
		return
	}
	given = share
	kept -= given
	whole = kept == 0
	return kept, given, whole
}

func Turned(a, b int8) (first, second int8) {
	first, second = a, b
	return second, first
}

func Spread(a, b int8) (int8, int8) { return Turned(a, b) }

func Clash(result2 int8) (int8, int8) { return result2, 1 }

func Fractions(a int8) (int8, float64) { return a, 1 }
G
rules <<'Y'
  - { id: DIVIDE-1, name: the parts join to the number, function: calc.Divide, requires: ["b != 0", "b != -1"], ensures: ["result1 * b + result2 == a"] }
  - { id: DIVIDE-2, name: the results are the other way round, function: calc.Divide, requires: ["a == 7", "b == 2"], ensures: ["result1 == 1", "result2 == 3"] }
  - { id: SPLIT-1, name: nothing is lost, function: calc.Split, ensures: ["kept + given == total", "whole == (kept == 0 && share == total && total >= 0)"] }
  - { id: SPLIT-2, name: a refused share is given, function: calc.Split, requires: ["total == 5", "share == 6"], ensures: ["given == share"] }
  - { id: TURNED-1, name: named results are set together, function: calc.Turned, ensures: ["first == b", "second == a"] }
  - { id: SPREAD-1, name: the results of a call are returned in their order, function: calc.Spread, ensures: ["result1 == b", "result2 == a"] }
  - { id: SPREAD-2, name: the results of a call change places, function: calc.Spread, requires: ["a == 1", "b == 2"], ensures: ["result1 == a"] }
  - { id: CLASH, name: a parameter has the name of a result, function: calc.Clash, ensures: ["true"] }
  - { id: FRACTIONS, name: a fraction among the results, function: calc.Fractions, ensures: ["result1 == a"] }
Y
prove
