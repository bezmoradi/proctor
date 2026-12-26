#!/bin/sh
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/prove/lib.sh
project switches
code <<'G'
type Kind uint8

const (
	Small Kind = iota + 1
	Medium
	Large
)

const step int8 = 4

func Price(k Kind) uint8 {
	switch k {
	case Small, Medium:
		return 10
	default:
		return 0
	case Large:
		return 30
	}
}

func Grade(points int8) (grade int8) {
	switch p := points / step; {
	case p < 0:
		grade = -1
	case p < 5:
		grade = 1
		fallthrough
	case p < 10:
		grade += 2
	default:
		grade = 9
	}
	return grade
}

func Lazy(a, b int8) int8 {
	switch a {
	case 0, 100 / b:
		return 1
	}
	return 2
}

func Stops(a int8) int8 {
	switch a {
	case 1:
		if a > 0 {
			break
		}
		return 1
	}
	return a
}

func Types(a int8) int8 {
	switch any(a).(type) {
	}
	return a
}
G
rules <<'Y'
  - { id: PRICE-1, name: each case and the default give their value, function: calc.Price, ensures: ["(result == 10) == (k == 1 || k == 2)", "(result == 30) == (k == 3)", "result == 0 || k >= 1 && k <= 3"] }
  - { id: PRICE-2, name: the second value of a case is left out, function: calc.Price, requires: ["k == 2"], ensures: ["result == 0"] }
  - { id: GRADE-1, name: fallthrough goes on with the next case, function: calc.Grade, ensures: ["points > -4 || grade == -1", "points <= -4 || points >= 20 || grade == 3", "points < 20 || points >= 40 || grade == 2", "points < 40 || grade == 9"] }
  - { id: GRADE-2, name: fallthrough is left out, function: calc.Grade, requires: ["points == 8"], ensures: ["grade == 1"] }
  - { id: LAZY-1, name: a value after the one that matched isn't calculated, function: calc.Lazy, requires: ["a == 0 || b != 0"], ensures: ["a != 0 || result == 1"] }
  - { id: LAZY-2, name: a value before a match is calculated, function: calc.Lazy, requires: ["a == 1", "b == 0"], ensures: ["true"] }
  - { id: STOPS, name: break leaves the switch, function: calc.Stops, ensures: ["result == a"] }
  - { id: TYPES, name: a switch over types isn't translated, function: calc.Types, ensures: ["result == a"] }
Y
prove
