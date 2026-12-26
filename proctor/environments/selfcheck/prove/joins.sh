#!/bin/sh
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/prove/lib.sh
project joins
code <<'G'
type person struct {
	Name string
	Age  int8
}

func Bytes(s string) []byte { return []byte(s) }

func BytesBehind(s string) []byte {
	out := make([]byte, len(s))
	return append(out, s...)
}

func Greet(s string) string { return "hi " + s + "!" }

func GreetLate(s string) string {
	s += "hi "
	return s + "!"
}

func Add(s, t string) string {
	s += t
	return s
}

func AddTurned(s, t string) string {
	t += s
	return t
}

func Before(b []byte) string {
	s := string(b)
	b[0] = 'x'
	return s
}

func After(b []byte) string {
	b[0] = 'x'
	return string(b)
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
  - { id: BYTES-1, name: the bytes of a text of any length, function: calc.Bytes, ensures: ["result != nil && len(result) == len(s)", "every(k, 0, len(s), result[k] == s[k])"] }
  - { id: BYTES-2, name: the bytes behind the zeros, function: calc.BytesBehind, requires: ['s == "a"'], ensures: ["result[0] == s[0]"] }
  - { id: GREET-1, name: a text of any length between two others, function: calc.Greet, ensures: ["len(result) == len(s) + 4 && result[0] == 'h' && result[len(s) + 3] == '!'", "every(k, 0, len(s), result[k + 3] == s[k])"] }
  - { id: GREET-2, name: the text comes first, function: calc.GreetLate, requires: ['s == "bo"'], ensures: ['result == "hi bo!"'] }
  - { id: ADD-1, name: two texts of any length, function: calc.Add, ensures: ["len(result) == len(s) + len(t)", "every(k, 0, len(s), result[k] == s[k])", "every(k, 0, len(t), result[len(s) + k] == t[k])"] }
  - { id: ADD-2, name: two texts the wrong way round, function: calc.AddTurned, requires: ['s == "a"', 't == "b"'], ensures: ['result == "ab"'] }
  - { id: LETTER-1, name: a text made of bytes does not change with them, function: calc.Before, requires: ["len(b) > 0"], ensures: ["len(result) == len(b) && after(b)[0] == 'x'", "every(k, 0, len(b), result[k] == b[k])"] }
  - { id: LETTER-2, name: a text made after the change has it, function: calc.After, requires: ["len(b) == 1", "b[0] == 'a'"], ensures: ["result[0] == b[0]"] }
  - { id: RENAME-1, name: a text is written into a list, function: calc.Rename, requires: ["len(x) > 0", 'name == "bo"'], ensures: ['after(x)[0] == "bo"', "every(k, 1, len(x), len(after(x)[k]) == len(x[k]))"] }
  - { id: RENAME-2, name: a text is written into a copy of the list, function: calc.RenameNew, requires: ["len(x) == 1", 'x[0] == "al"', 'name == "bo"'], ensures: ['after(x)[0] == "bo"'] }
  - { id: PAIR-1, name: a list of two texts, function: calc.Pair, ensures: ["len(result) == 2 && len(result[0]) == len(a) && len(result[1]) == len(b)", "every(k, 0, len(b), result[1][k] == b[k])"] }
  - { id: PAIR-2, name: the first text twice, function: calc.PairSame, requires: ['a == "a"', 'b == ""'], ensures: ["len(result[1]) == len(b)"] }
  - { id: MORE-1, name: a joined text is added to a list of texts, function: calc.More, requires: ['name == "bo"'], ensures: ["len(result) == len(x) + 1", 'result[len(x)] == "bo!"', "every(k, 0, len(x), len(result[k]) == len(x[k]))"] }
  - { id: SHOUT-1, name: a text in a struct of a list grows, function: calc.Shout, requires: ["len(p) > 0", 'p[0].Name == "al"'], ensures: ['after(p)[0].Name == "al!" && after(p)[0].Age == p[0].Age'] }
  - { id: SHOUT-2, name: a text in a copy of the struct grows, function: calc.ShoutCopy, requires: ["len(p) == 1", 'p[0].Name == "al"', "p[0].Age == 3"], ensures: ['after(p)[0].Name == "al!"'] }
Y
prove
