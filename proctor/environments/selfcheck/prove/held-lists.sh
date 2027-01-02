#!/bin/sh
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/prove/lib.sh
project held-lists
code <<'G'
import (
	"slices"
	"strings"
)

type Rule struct {
	Words []string
	On    bool
}

func Starts(r []string, w string) bool {
	return len(r) > 0 && (slices.Contains(r, w) || strings.HasPrefix(r[0], w))
}

type Tree struct{ Kids []Tree }

func Covers(rules []Rule, word string) bool {
	for _, r := range rules {
		if len(r.Words) > 0 && r.Words[0] == word {
			return true
		}
	}
	return false
}

func Careless(rules []Rule, word string) bool {
	for _, r := range rules {
		if len(r.Words) > 0 && r.Words[0] == word {
			return true
		}
	}
	return len(rules) == 0
}

func Unchecked(rules []Rule, word string) bool { return len(rules) > 0 && rules[0].Words[0] == word }

func Wipe(rules []Rule) {
	if len(rules) > 0 && len(rules[0].Words) > 0 {
		rules[0].Words[0] = ""
	}
}

func Drop(rules []Rule) {
	if len(rules) > 0 {
		rules[0].Words = nil
	}
}

func Grow(rules []Rule) {
	if len(rules) > 0 {
		rules[0].Words = append(rules[0].Words, "x")
	}
}

func Pair(on bool) []Rule { return []Rule{{Words: []string{"a", "b"}, On: on}, {}} }

func Count(rules []Rule) int {
	n := 0
	for _, r := range rules {
		for range r.Words {
			n++
		}
	}
	return n
}

func Kept(rules []Rule) []Rule {
	var out []Rule
	for _, r := range rules {
		if r.On {
			out = append(out, r)
		}
	}
	return out
}

func Mark(grid [][]int, row []int) {
	if len(grid) > 0 && len(grid[0]) > 0 {
		grid[0][0] = 7
	}
}

func Hit(grid [][]int, row []int) {
	if len(grid) > 0 && len(grid[0]) == 2 {
		grid[0][1] = 7
	}
}

func Push(grid [][]int, row []int) {
	if len(grid) > 0 {
		grid[0] = append(grid[0], 7)
	}
}

type Box struct{ N []int }

func Ptr(b *Box, grid [][]int) {
	if len(grid) > 0 && len(grid[0]) == 2 {
		grid[0][1] = 7
	}
}

func Clear(grid [][]int, row []int) {
	for i := range grid {
		if len(grid[i]) == 2 {
			grid[i][1] = 0
		}
	}
}

func Words(rules []Rule, w []string) {
	if len(rules) > 0 && len(rules[0].Words) == 2 {
		rules[0].Words[1] = ""
	}
}

func Inner(c [][][]int, g [][]int) {
	if len(c) > 0 && len(c[0]) == 2 {
		c[0][1] = nil
	}
}

func Many(g [][]int) bool {
	if len(g) != 5 {
		return false
	}
	for _, x := range g {
		if len(x) != 1 || cap(x) != 2 {
			return false
		}
	}
	old := g[4][0]
	g[3][0] = g[4][0] + 1
	return g[4][0] != old
}

func Deep(c [][][]int8) int8 {
	if len(c) > 0 && len(c[0]) > 0 && len(c[0][0]) > 0 {
		return c[0][0][0]
	}
	return 0
}

func Kids(t []Tree) int { return len(t) }
G
rules <<'Y'
  - { id: COVERS-1, name: no rules cover nothing, function: calc.Covers, ensures: ["len(rules) > 0 || !result"] }
  - { id: COVERS-2, name: a word that is covered is the first of a rule, function: calc.Covers, ensures: ["!result || some(i, 0, len(rules), len(rules[i].Words) > 0 && rules[i].Words[0] == word)"] }
  - { id: COVERS-3, name: no rules cover every word, function: calc.Careless, ensures: ["len(rules) > 0 || !result"] }
  - { id: COVERS-4, name: a rule without words, function: calc.Unchecked, ensures: ["len(rules) > 0 || !result"] }
  - { id: WIPE-1, name: the first word is wiped, function: calc.Wipe, ensures: ['len(rules) == 0 || len(rules[0].Words) == 0 || after(rules)[0].Words[0] == ""'] }
  - { id: WIPE-2, name: another rule keeps its word, function: calc.Wipe, ensures: ["len(rules) < 2 || len(rules[1].Words) == 0 || after(rules)[1].Words[0] == rules[1].Words[0]"] }
  - { id: DROP-1, name: the words are nil, function: calc.Drop, ensures: ["len(rules) == 0 || after(rules)[0].Words == nil"] }
  - { id: DROP-2, name: nil and empty are told apart, function: calc.Drop, ensures: ["len(rules) == 0 || rules[0].Words == nil || after(rules)[0].Words != nil"] }
  - { id: GROW-1, name: a word more, function: calc.Grow, ensures: ['len(rules) == 0 || len(after(rules)[0].Words) == len(rules[0].Words) + 1'] }
  - { id: GROW-2, name: an append leaves the other rules alone, function: calc.Grow, ensures: ["len(rules) < 2 || len(rules[1].Words) == 0 || after(rules)[1].Words[0] == rules[1].Words[0]"] }
  - { id: PAIR-1, name: two rules written out, function: calc.Pair, ensures: ['len(result) == 2 && len(result[0].Words) == 2 && result[0].Words[1] == "b" && result[1].Words == nil'] }
  - { id: COUNT-1, name: at most four words, function: calc.Count, requires: ["len(rules) <= 2", "every(i, 0, len(rules), len(rules[i].Words) <= 2)"], ensures: ["result <= 4"] }
  - { id: KEPT-1, name: only rules that are on, function: calc.Kept, ensures: ["every(i, 0, len(result), result[i].On)"], loops: [{ loop: "for _, r := range rules", keeps: ["every(i, 0, len(out), out[i].On)"] }] }
  - { id: MARK-1, name: a row can be a part of the grid, function: calc.Mark, ensures: ["len(row) == 0 || after(row)[0] == row[0]"] }
  - { id: HIT-1, name: a row can start in the middle of an inner list, function: calc.Hit, ensures: ["len(row) == 0 || after(row)[0] == row[0]"] }
  - { id: PUSH-1, name: a row can lie in the spare room of an inner list, function: calc.Push, ensures: ["len(row) == 0 || after(row)[0] == row[0]"] }
  - { id: PTR-1, name: a list behind a pointer can be a part of an inner list, function: calc.Ptr, ensures: ["b == nil || len(b.N) == 0 || after(b.N)[0] == b.N[0]"] }
  - { id: CLEAR-1, name: a loop that writes the second items, function: calc.Clear, ensures: ["len(row) == 0 || after(row)[0] == row[0]"], loops: [{ loop: "for i := range grid", keeps: ["len(row) == 0 || row[0] == before(row)[0]"] }] }
  - { id: WORDS-1, name: texts can lie in the words of a rule, function: calc.Words, ensures: ["len(w) == 0 || after(w)[0] == w[0]"] }
  - { id: INNER-1, name: lists can lie in an inner list of lists, function: calc.Inner, ensures: ["len(g) == 0 || g[0] == nil || after(g)[0] != nil"] }
  - { id: MANY-1, name: the two lists that share are named, function: calc.Many, ensures: ["!result"] }
  - { id: STARTS-1, name: two library calls beside each other, function: calc.Starts, ensures: ["len(r) > 0 || !result"] }
  - { id: DEEP-1, name: three lists deep, function: calc.Deep, ensures: ["result != 5"] }
  - { id: KIDS-1, name: a list of its own kind, function: calc.Kids, ensures: ["result >= 0"] }
  - { id: SAME-1, name: items that hold a list, function: calc.Drop, ensures: ["len(rules) < 2 || after(rules)[1] == rules[1]"] }
  - { id: SORTED-1, name: a list of texts isn't sorted by a word, function: calc.Drop, ensures: ["len(rules) < 2 || sorted(rules[1].Words)"] }
  - { id: APART-1, name: lists in items, function: calc.Drop, ensures: ["len(rules) < 2 || apart(rules[0].Words, rules[1].Words)"] }
Y
prove
