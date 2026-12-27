#!/bin/sh
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/prove/lib.sh
project prefix
code <<'G'
import text "strings"

func Option(s string) bool { return text.HasPrefix(s, "--") }

func Starts(s, p string) bool { return text.HasPrefix(s, p) }

func Rest(s, p string) (string, bool) { return text.CutPrefix(s, p) }

func Fixed() bool {
	return text.HasPrefix("", "") && text.HasPrefix("\xffa", "\xff") && !text.HasPrefix("a", "ab") && !text.HasPrefix("\xc3\xa9", "\xc3\xa8")
}

func Inside(s string) bool { return text.HasPrefix(s[1:], "a") }
G
rules <<'Y'
  - { id: PRE-1, name: an option starts with two dashes, function: calc.Option, ensures: ["result == (len(s) >= 2 && s[0] == '-' && s[1] == '-')"] }
  - { id: PRE-2, name: an option has a name, function: calc.Option, ensures: ["!result || len(s) > 2"] }
  - { id: PRE-3, name: a text starts with its first part, function: calc.Starts, ensures: ["result == (len(p) <= len(s) && s[0:len(p)] == p)"] }
  - { id: PRE-4, name: no text starts with an empty one, function: calc.Starts, ensures: ["!result || len(p) > 0"] }
  - { id: PRE-5, name: without the prefix the text stays whole, function: calc.Rest, ensures: ["result2 == (len(p) <= len(s) && s[0:len(p)] == p)", "result2 && result1 == s[len(p):len(s)] || !result2 && result1 == s"] }
  - { id: PRE-6, name: without the prefix nothing is left, function: calc.Rest, ensures: ["result2 || len(result1) == 0"] }
  - { id: PRE-7, name: bytes that are not UTF-8 count as they are, function: calc.Fixed, ensures: ["result"] }
  - { id: PRE-8, name: the text is worked out first, function: calc.Inside, ensures: ["true"] }
Y
prove
