#!/bin/sh
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/prove/lib.sh
project find-known
mkdir calc/strings
printf 'package strings\n\nfunc HasPrefix(s, prefix string) bool { return len(s) == len(prefix) }\n' >calc/strings/strings.go
code <<'G'
import (
	"slices"
	text "strings"

	"example.invalid/calc/calc/strings"
)

type weighed struct {
	Weight float64
	N      int
}

func Known(v string) bool { return slices.Contains([]string{"a", "bc"}, v) }

func Weighed(x []weighed, v weighed) bool { return slices.Contains(x, v) }

func Lists(x []int) bool { return slices.Contains([]any{1, "a"}, any(x[0])) }

func Own(s string) bool { return strings.HasPrefix(s, "a") }

func Kept(s string) bool {
	starts := text.HasPrefix
	return starts(s, "a")
}

func Ends(s string) bool { return text.HasSuffix(s, "a") }
G
rules <<'Y'
  - { id: KEY-1, name: a list of constant texts, function: calc.Known, ensures: ['result == (v == "a" || v == "bc")'] }
  - { id: KEY-2, name: only the first of them, function: calc.Known, ensures: ["!result || len(v) == 1"] }
  - { id: OWN-1, name: a package of the same name is read itself, function: calc.Own, ensures: ["result == (len(s) == 1)"] }
  - { id: OWN-2, name: the function as a value, function: calc.Kept, ensures: ["true"] }
  - { id: OWN-3, name: another function of the package, function: calc.Ends, ensures: ["true"] }
  - { id: ITEM-1, name: a struct with a fraction, function: calc.Weighed, ensures: ["true"] }
  - { id: ITEM-2, name: a list of anything, function: calc.Lists, ensures: ["true"] }
Y
prove
