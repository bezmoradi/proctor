#!/bin/sh
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/prove/lib.sh
project items
code <<'G'
type size struct{ Wide, High int8 }

type box struct {
	size
	Full bool
}

type basket struct {
	owner  string
	prices []int16
}

func Highest(b []box) (high int8) {
	for i := range b {
		if b[i].High > high {
			high = b[i].High
		}
	}
	return high
}

func Any(on []bool) bool {
	for _, v := range on {
		if v {
			return true
		}
	}
	return false
}

func Zero(b []byte) bool { return len(b) > 0 && b[0] == 0 }

func First(b basket) int16 { return b.prices[0] }

func (b *basket) Cheapest() int16 { return b.prices[0] }
G
rules <<'Y'
  - { id: HIGHEST-1, name: the highest of up to two boxes, function: calc.Highest, requires: ["len(b) <= 2"], ensures: ["every(i, 0, len(b), b[i].High <= high)", "len(b) == 0 || b[0].size.High <= high"] }
  - { id: HIGHEST-2, name: a box can be below zero, function: calc.Highest, requires: ["len(b) == 1", "b[0].Wide == 1", "b[0].size.High == -2", "b[0].Full"], ensures: ["high == b[0].High"] }
  - { id: ANY-1, name: one of up to three is on, function: calc.Any, requires: ["len(on) <= 3"], ensures: ["result == some(i, 0, len(on), on[i])"] }
  - { id: ANY-2, name: the first is on, function: calc.Any, requires: ["len(on) == 2", "!on[0]", "on[1]"], ensures: ["result == on[0]"] }
  - { id: ZERO-1, name: a list of bytes is a list of numbers, function: calc.Zero, requires: ["len(b) == 2", "b[0] == 40", "b[1] == 41"], ensures: ["result"] }
  - { id: BASKET-1, name: a list and a text in a struct, function: calc.First, requires: ['b.owner == "me"', "len(b.prices) == 2", "b.prices[0] == 9", "b.prices[1] == 3"], ensures: ["result == b.prices[1]"] }
  - { id: BASKET-2, name: a list in a struct has its first item, function: calc.First, requires: ["len(b.prices) > 0"], ensures: ["result == b.prices[0]"] }
  - { id: BASKET-3, name: a list behind a pointer, function: calc.basket.Cheapest, requires: ["b != nil", "len(b.prices) > 0"], ensures: ["result == b.prices[0]", "len(after(b.prices)) == len(b.prices)"] }
Y
prove
