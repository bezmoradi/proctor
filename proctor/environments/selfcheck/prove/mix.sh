#!/bin/sh
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/prove/lib.sh
project mix
code <<'G'
func Same(a uint8) uint8 { return a }

func Loop(a uint8) uint8 {
	for {
	}
}
G
proven='  - { id: YES, name: it holds, function: calc.Same, ensures: ["result == a"] }'
broken='  - { id: NO, name: it breaks, function: calc.Same, requires: ["a == 1"], ensures: ["result == 2"] }'
unknown='  - { id: MAYBE, name: nobody knows, function: calc.Loop, ensures: ["true"] }'
invalid='  - { id: WRONG, name: it says nothing, function: calc.Same, ensures: ["a"] }'
mix() {
	echo "== $1"
	shift
	for p in "$@"; do echo "$p"; done | rules
	prove | grep -E '^(PROVEN|BROKEN|UNKNOWN|INVALID|[0-9]+ proof|RESULT|exit)'
}
mix proven "$proven"
mix unknown "$proven" "$unknown"
mix broken "$unknown" "$broken" "$proven"
mix invalid "$proven" "$broken" "$invalid" "$unknown"
cat >proctor/proofs/more.yaml <<Y
proofs:
  - { id: LAST, name: from the second file, function: calc.Same, ensures: ["result == a"] }
Y
printf '  - { id: more, path: proofs/more.yaml }\n' >>proctor/manifest.yaml
mix two-files "$proven"
cd calc && prove | tail -n 2
