#!/bin/sh
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/prove/lib.sh
project joins
code <<'G'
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
Y
prove
