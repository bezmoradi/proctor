#!/bin/sh
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/prove/lib.sh
project named
code <<'G'
type person struct {
	Name string
	Age  int8
}

func Rename(x []string, name string) { x[0] = name }

func RenameNew(x []string, name string) {
	x = append(x[:0:0], x...)
	x[0] = name
}

func Pair(a, b string) []string { return []string{a, b} }

func PairSame(a, b string) []string { return []string{a, a} }

func More(x []string, name string) []string { return append(x, name+"!") }

func Shout(p []person) { p[0].Name += "!" }

func ShoutCopy(p []person) {
	first := p[0]
	first.Name += "!"
}
G
rules <<'Y'
  - { id: RENAME-1, name: a text is written into a list, function: calc.Rename, requires: ["len(x) > 0", 'name == "bo"'], ensures: ['after(x)[0] == "bo"', "every(k, 1, len(x), len(after(x)[k]) == len(x[k]))"] }
  - { id: RENAME-2, name: a text is written into a copy of the list, function: calc.RenameNew, requires: ["len(x) == 1", 'x[0] == "al"', 'name == "bo"'], ensures: ['after(x)[0] == "bo"'] }
  - { id: PAIR-1, name: a list of two texts, function: calc.Pair, ensures: ["len(result) == 2 && len(result[0]) == len(a) && len(result[1]) == len(b)", "every(k, 0, len(b), result[1][k] == b[k])"] }
  - { id: PAIR-2, name: the first text twice, function: calc.PairSame, requires: ['a == "a"', 'b == ""'], ensures: ["len(result[1]) == len(b)"] }
  - { id: MORE-1, name: a joined text is added to a list of texts, function: calc.More, requires: ['name == "bo"'], ensures: ["len(result) == len(x) + 1", 'result[len(x)] == "bo!"', "every(k, 0, len(x), len(result[k]) == len(x[k]))"] }
  - { id: SHOUT-1, name: a text in a struct of a list grows, function: calc.Shout, requires: ["len(p) > 0", 'p[0].Name == "al"'], ensures: ['after(p)[0].Name == "al!" && after(p)[0].Age == p[0].Age'] }
  - { id: SHOUT-2, name: a text in a copy of the struct grows, function: calc.ShoutCopy, requires: ["len(p) == 1", 'p[0].Name == "al"', "p[0].Age == 3"], ensures: ['after(p)[0].Name == "al!"'] }
Y
prove
