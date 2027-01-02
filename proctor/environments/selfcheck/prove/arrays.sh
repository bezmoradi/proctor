#!/bin/sh
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/prove/lib.sh
project arrays
code <<'G'
type Tier struct {
	Name  string
	Rates [2]int
}

type Door struct {
	Kind  string
	Level int8
}

type House struct{ Doors [2]Door }

func First(tiers []Tier) int {
	if len(tiers) == 0 {
		return 0
	}
	return tiers[0].Rates[0]
}

func Wrong(tiers []Tier) int {
	if len(tiers) == 0 {
		return 1
	}
	return tiers[0].Rates[1]
}

func At(r [3]int8, i int) int8 { return r[i] }

func Sum(r [3]int8) int {
	total := 0
	for i, n := range r {
		total += int(n) * (i + 1)
	}
	return total
}

func Swap(g [2][2]int8) [2][2]int8 {
	g[0][1], g[1][0] = g[1][0], g[0][1]
	return g
}

func Raise(tiers []Tier, by int) {
	if len(tiers) > 0 {
		tiers[0].Rates[1] = by
	}
}

func Lock(h *House) { h.Doors[1].Kind = "shut" }

func Same(h House) bool { return h.Doors[0] == h.Doors[1] }

func Twins(tiers []Tier) bool { return len(tiers) > 1 && tiers[0].Rates == tiers[1].Rates }

func Built(n int8) [3]int8 { return [3]int8{2: n} }

func Shared(tiers []Tier, x []int) {
	if len(tiers) > 0 {
		tiers[0].Rates[0] = 1
	}
}

func Written(tiers []Tier, x []int) {
	if len(x) > 0 {
		x[0] = 1
	}
}

type Grades struct{ Marks [2]int }

func Pointed(g *Grades, x []int) {
	if len(x) > 0 {
		x[0] = 1
	}
}

func Apply(total int8, by [2]int8) int8 {
	for range 2 {
		if by[0] > 0 && total < 100 {
			total++
		}
	}
	return total
}

func Grid(rows [][2]int, x []int) {
	if len(x) > 0 {
		x[0] = 1
	}
}

func Part(r [3]int8) []int8 { return r[1:] }

func Put(r [3]int8, i int) [3]int8 {
	r[i] = 0
	return r
}
G
rules <<'Y'
  - { id: FIRST-1, name: no tiers give no rate, function: calc.First, ensures: ["len(tiers) > 0 || result == 0", "len(tiers) == 0 || result == tiers[0].Rates[0]"] }
  - { id: FIRST-2, name: a bug in the function, function: calc.Wrong, ensures: ["len(tiers) > 0 || result == 0"] }
  - { id: FIRST-3, name: another bug in it, function: calc.Wrong, ensures: ["len(tiers) == 0 || result == tiers[0].Rates[0]"] }
  - { id: AT-1, name: an index outside panics, function: calc.At, requires: ["i >= 0", "i <= 3"], ensures: ["i != 2 || result == r[2]"] }
  - { id: AT-2, name: every index, function: calc.At, requires: ["i >= 0", "i < 3"], ensures: ["result == r[0] || result == r[1] || result == r[2]", "i != 2 || result == r[2]"] }
  - { id: SUM-1, name: a range loop, function: calc.Sum, ensures: ["result == r[0] + 2*r[1] + 3*r[2]"] }
  - { id: SWAP-1, name: an array of arrays, function: calc.Swap, ensures: ["result[0][1] == g[1][0]", "result[1][0] == g[0][1]", "result[1][1] == g[1][1]"] }
  - { id: SWAP-2, name: a wrong rule, function: calc.Swap, ensures: ["result[0][1] == g[0][1]"] }
  - { id: RAISE-1, name: a write in an item, function: calc.Raise, ensures: ["len(tiers) == 0 || after(tiers)[0].Rates[1] == by", "len(tiers) == 0 || after(tiers[0].Rates[0]) == tiers[0].Rates[0]"] }
  - { id: LOCK-1, name: behind a pointer, function: calc.Lock, requires: ["h != nil"], ensures: ["after(h.Doors[1].Kind) == \"shut\"", "after(h.Doors)[0].Kind == h.Doors[0].Kind"] }
  - { id: LOCK-2, name: a wrong rule, function: calc.Lock, requires: ["h != nil"], ensures: ["after(h.Doors[0].Kind) == \"shut\""] }
  - { id: SAME-1, name: items of an array compared, function: calc.Same, ensures: ["result == (h.Doors[0].Kind == h.Doors[1].Kind && h.Doors[0].Level == h.Doors[1].Level)"] }
  - { id: TWINS-1, name: whole arrays compared, function: calc.Twins, ensures: ["!result || tiers[0].Rates == tiers[1].Rates"] }
  - { id: BUILT-1, name: a literal, function: calc.Built, ensures: ["result[0] == 0 && result[1] == 0 && result[2] == n"] }
  - { id: SHARED-1, name: a list can be a part of the array, function: calc.Shared, ensures: ["len(x) == 0 || after(x)[0] == x[0]"] }
  - { id: WRITTEN-1, name: the array can hold the list, function: calc.Written, ensures: ["len(tiers) == 0 || after(tiers)[0].Rates[0] == tiers[0].Rates[0]"] }
  - { id: POINTED-1, name: an array behind a pointer can hold it, function: calc.Pointed, requires: ["g != nil"], ensures: ["after(g.Marks[0]) == g.Marks[0]"] }
  - { id: PART-1, name: a part of an array, function: calc.Part, ensures: ["len(result) == 2"] }
  - { id: PUT-1, name: a write at an index that varies, function: calc.Put, ensures: ["result[0] == 0"] }
  - { id: GRID-1, name: items that are arrays, function: calc.Grid, ensures: ["len(rows) == 0 || after(rows)[0][1] == rows[0][1]"] }
  - { id: LOOP-1, name: a rule at a loop, function: calc.Apply, ensures: ["by[0] > 0 || result == total"], loops: [{ loop: "for range 2", keeps: ["by[0] > 0 || total == before(total)", "before(by[0]) == by[0]"] }] }
  - { id: RULE-0, name: a name of its own in every, function: calc.Sum, ensures: ["every(r, 0, 3, r[0] == 0)"] }
  - { id: RULE-1, name: a whole array, function: calc.Sum, ensures: ["result == r"] }
  - { id: RULE-2, name: an index that varies, function: calc.Sum, ensures: ["every(i, 0, 3, r[i] < result)"] }
  - { id: RULE-3, name: an item outside, function: calc.Sum, ensures: ["result == r[3]"] }
  - { id: RULE-4, name: an index that varies in an item, function: calc.First, ensures: ["every(i, 0, 2, len(tiers) == 0 || tiers[0].Rates[i] < result)"] }
  - { id: RULE-5, name: an item outside in an item, function: calc.First, ensures: ["len(tiers) == 0 || tiers[0].Rates[2] < result"] }
Y
prove
