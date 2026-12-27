#!/bin/sh
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/prove/lib.sh
project suffix
code <<'G'
import "strings"

func Ends(s, end string) bool { return strings.HasSuffix(s, end) }

func Without(s, start string) string { return strings.TrimPrefix(s, start) }

func Short(s, end string) string { return strings.TrimSuffix(s, end) }

func Fixed() bool {
	return strings.HasSuffix("", "") && strings.HasSuffix("a\xff", "\xff") && !strings.HasSuffix("b", "ab") && strings.TrimSuffix("aaa", "a") == "aa" && strings.TrimPrefix("aaa", "a") == "aa"
}
G
rules <<'Y'
  - { id: END-1, name: a text ends with its last part, function: calc.Ends, ensures: ["result == (len(end) <= len(s) && s[len(s)-len(end):len(s)] == end)"] }
  - { id: END-2, name: no text ends with an empty one, function: calc.Ends, ensures: ["!result || len(end) > 0"] }
  - { id: START-1, name: the start goes once or the text stays, function: calc.Without, ensures: ["result == s || len(result) + len(start) == len(s) && s[0:len(start)] == start && result == s[len(start):len(s)]", "len(s) < len(start) || s[0:len(start)] != start || len(result) < len(s) || len(start) == 0"] }
  - { id: START-2, name: the text always gets shorter, function: calc.Without, ensures: ["len(result) < len(s) || len(s) == 0"] }
  - { id: SHORT-1, name: the end goes once or the text stays, function: calc.Short, ensures: ["result == s || len(result) + len(end) == len(s) && s[len(result):len(s)] == end && result == s[0:len(result)]", "len(s) < len(end) || s[len(s)-len(end):len(s)] != end || len(result) < len(s) || len(end) == 0"] }
  - { id: SHORT-2, name: the text stays, function: calc.Short, ensures: ["result == s"] }
  - { id: FIXED-1, name: bytes that are not UTF-8 and repeated ends, function: calc.Fixed, ensures: ["result"] }
Y
prove
