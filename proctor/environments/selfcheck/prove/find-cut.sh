#!/bin/sh
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/prove/lib.sh
project find-cut
code <<'G'
import "strings"

func Pair(s string) (string, string, bool) { return strings.Cut(s, "=") }

func Split(s, by string) (string, string, bool) { return strings.Cut(s, by) }

func Overlap() (string, string, bool) { return strings.Cut("aaab", "aa") }

func Whole(s string) (string, string, bool) { return strings.Cut(s, "") }
G
rules <<'Y'
  - { id: CUT-1, name: the first mark cuts, function: calc.Pair, ensures: ["every(i, 0, len(result1), result1[i] != '=')", "result3 || result1 == s && len(result2) == 0", "!result3 || s[len(result1)] == '=' && result2 == s[len(result1)+1:len(s)]"] }
  - { id: CUT-2, name: the last mark cuts, function: calc.Pair, ensures: ["every(i, 0, len(result2), result2[i] != '=')"] }
  - { id: CUT-3, name: the first part starts the text, function: calc.Split, ensures: ["!result3 || s[0:len(result1)] == result1"] }
  - { id: CUT-6, name: what is cut out is the separator, function: calc.Split, ensures: ["!result3 || s[len(result1):len(result1)+len(by)] == by"] }
  - { id: CUT-4, name: overlapping matches, function: calc.Overlap, ensures: ["result3 && len(result1) == 0 && len(result2) == 2 && result2[0] == 'a' && result2[1] == 'b'"] }
  - { id: CUT-5, name: an empty separator cuts at the start, function: calc.Whole, ensures: ["result3 && len(result1) == 0 && result2 == s"] }
Y
prove
