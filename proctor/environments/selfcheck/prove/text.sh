#!/bin/sh
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/prove/lib.sh
project text
code <<'G'
func Yes(s string) bool { return s == "yes" }

func Broken(s string) bool { return len(s) > 0 && (s[0] == 0x80 || s[0] == '\xff') }

func Last(s string) byte { return s[len(s)-1] }

func Digit(n uint8) byte { return "0123456789abcdef"[n&15] }

func Kind(n int8) string {
	if n < 0 {
		return "low"
	}
	return ""
}

func After(s string) string { return s[1:] }

func Balanced(s string) bool {
	depth := 0
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '(':
			depth++
		case ')':
			depth--
		}
	}
	return depth == 0
}

func Count(s string, c byte) (n int) {
	for i := range len(s) {
		if s[i] == c {
			n++
		}
	}
	return n
}
G
rules <<'Y'
  - { id: YES-1, name: a text equals a constant, function: calc.Yes, ensures: ['result == (s == "yes")', "!result || len(s) == 3"] }
  - { id: YES-2, name: a text that only starts so is another one, function: calc.Yes, requires: ['s == "yesx"'], ensures: ["result"] }
  - { id: BROKEN-1, name: bytes that are no characters, function: calc.Broken, ensures: ['result == (len(s) > 0 && (s[0] == 128 || s[0] == 255))'] }
  - { id: BROKEN-2, name: the bytes 0x80 and 0xff in a rule, function: calc.Broken, requires: ['s == "\x80\xff"'], ensures: ["!result"] }
  - { id: LAST-1, name: a byte is its number, function: calc.Last, requires: ['s == "a\xff"'], ensures: ["result == 'a'"] }
  - { id: LAST-2, name: an empty text has no last byte, function: calc.Last, requires: ["len(s) == 0"], ensures: ["true"] }
  - { id: DIGIT-1, name: a byte of a constant, function: calc.Digit, ensures: ["n > 9 || result == '0' + n", "n != 10 || result == 'a'", "n != 31 || result == 'f'"] }
  - { id: KIND-1, name: a text as a result, function: calc.Kind, ensures: ['(result == "low") == (n < 0)', 'n < 0 || result == ""'] }
  - { id: KIND-2, name: an empty text as a result, function: calc.Kind, requires: ["n == 1"], ensures: ["len(result) > 0"] }
  - { id: AFTER-1, name: a slice of a text, function: calc.After, requires: ["len(s) > 0"], ensures: ["result == s[1:]", "len(result) == len(s) - 1"] }
  - { id: BALANCED-1, name: brackets are balanced, function: calc.Balanced, requires: ["every(i, 0, len(s), s[i] == '(' || s[i] == ')')"], ensures: ["!result || len(s) == 0 || s[0] == '('"] }
  - { id: COUNT-1, name: a character is counted, function: calc.Count, requires: ["len(s) <= 3"], ensures: ["n == count(s, c)"] }
Y
prove
