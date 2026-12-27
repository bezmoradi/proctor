#!/bin/sh
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/prove/lib.sh
project find-text
code <<'G'
import "strings"

func Holds(s, part string) bool { return strings.Contains(s, part) }

func Dashed(s string) bool { return strings.Contains(s, "--") }
G
rules <<'Y'
  - { id: CON-1, name: a text holds each of its parts, function: calc.Holds, ensures: ["result == some(i, 0, len(s) - len(part) + 1, s[i:i+len(part)] == part)"] }
  - { id: CON-2, name: a text holds only itself, function: calc.Holds, ensures: ["!result || s == part"] }
  - { id: CON-3, name: dashes at the start are not seen, function: calc.Dashed, ensures: ["!result || s[0] != '-'"] }
Y
prove
