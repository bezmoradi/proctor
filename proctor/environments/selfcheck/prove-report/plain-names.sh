#!/bin/sh
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/prove-report/lib.sh
project plain-names
code <<'G'
func Same(a int8) int8 { return a }
G
rules <<'Y'
  - id: ODD
    name: "say \"no\"\tor\n\e[31mred\e[0m \x9b1m \u202Eback <b>"
    function: calc.Same
    ensures: ["result == a"]
Y
prove
proctor prove --json >"$tmp/document"
echo "exit $?"
echo "hidden characters in the document: $(LC_ALL=C tr -d '\n -~' <"$tmp/document" | wc -c | tr -d ' ')"
