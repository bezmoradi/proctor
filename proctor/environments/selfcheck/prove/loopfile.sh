#!/bin/sh
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/prove/lib.sh
project loopfile
code <<'G'
func Up(n int) (done int) {
	for i := 0; i < n; i++ {
		done++
	}
	return done
}
G
loops() {
	in_share || return 0
	echo "== $1"
	printf 'proofs:\n  - { id: UP, name: n, function: calc.Up, requires: ["0 <= n && n <= 3"], ensures: ["done == n"], loops: %s }\n' "$2" >proctor/proofs/rules.yaml
	proctor validate 2>&1 | grep -E '^(INVALID|INTEGRITY|RESULT)'
	prove | grep -E 'PRF-|INT-|exit [0-9]$|PROVEN'
}
line='loop: "for i := 0; i < n; i++"'
loops good "[{ $line, keeps: [\"done == i\"], decreases: n - i }]"
loops only-keeps "[{ $line, keeps: [\"done == i\"] }]"
loops only-decreases "[{ $line, decreases: n - i }]"
loops null-loops ''
loops no-loops '[]'
loops no-loop '[{ keeps: ["done == i"] }]'
loops blank-loop '[{ loop: " ", keeps: ["done == i"] }]'
loops no-rules "[{ $line }]"
loops empty-keeps "[{ $line, keeps: [], decreases: n - i }]"
loops blank-rule "[{ $line, keeps: [\"done == i\", \" \"] }]"
loops null-keeps "[{ $line, keeps: , decreases: n - i }]"
loops empty-decreases "[{ $line, keeps: [\"done == i\"], decreases: \"\" }]"
loops blank-decreases "[{ $line, keeps: [\"done == i\"], decreases: \" \" }]"
loops null-decreases "[{ $line, keeps: [\"done == i\"], decreases: }]"
loops decreases-not-text "[{ $line, decreases: 3 }]"
loops unknown-key "[{ $line, keep: [\"done == i\"] }]"
loops not-a-list "{ $line, decreases: n - i }"
