#!/bin/sh
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/prove/lib.sh
project slashes
code <<'G'
import "strings"

func Rooted(s string) bool { return strings.HasPrefix(s, "/") }
G
rules <<'Y'
  - { id: TEXT-1, name: a text may hold the marks of a comment, function: calc.Rooted, ensures: ['s != "//" || result', 's != "/*" || result'] }
  - { id: TEXT-2, name: a comment after such a text, function: calc.Rooted, ensures: ['s != "//" || result // rooted'] }
  - { id: TEXT-3, name: a comment inside a rule, function: calc.Rooted, ensures: ['s != "a" /* no root */ || !result'] }
Y
prove
