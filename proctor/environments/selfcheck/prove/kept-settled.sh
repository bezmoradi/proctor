#!/bin/sh
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/prove/lib.sh
project kept-settled
GOCACHE=$(go env GOCACHE) || exit 9
export GOCACHE HOME="$tmp/home"
mkdir "$HOME" || exit 9
code <<'G'
func At(x []int, n int) int {
	if n < 0 || n >= len(x) {
		return 0
	}
	return x[n]
}

func Next(a int8) int8 { return a + 1 }
G
{
	echo '  - id: LONG'
	echo '    name: a rule about a million triples, given twenty times'
	echo '    function: calc.At'
	echo '    ensures:'
	for n in $(seq 20); do
		echo "      - \"every(i, 0, 100, every(j, 0, 100, every(k, 0, 100, i * j != k + $n || i * j == k + $n)))\""
	done
	echo '    mutants: [{ id: ZERO, title: another number for no item, edits: [{ file: calc/calc.go, find: return 0, replace: return 1 }] }]'
	cat <<'Y'
  - id: WRAPS
    name: the next number is larger
    function: calc.Next
    ensures: ["result > a"]
    mutants: [{ id: SAME, title: the same number, edits: [{ file: calc/calc.go, find: a + 1, replace: a }] }]
Y
} | rules

logged() { grep -h "$1" "$HOME"/.proctor/logs/* 2>/dev/null; }
settled() { logged '"proof settled"' | grep -q '"proof":"WRAPS"'; }
one_at_a_time() { logged '"proofs started"' | grep -q '"workers":1}'; }
stopped() {
	rm -rf "$HOME/.proctor"
	proctor prove "$@" >"$tmp/said" 2>&1 &
	pid=$!
	n=0
	until settled || one_at_a_time; do
		n=$((n + 1))
		[ "$n" -lt 400 ] || { echo "nothing was settled in 40 seconds"; break; }
		sleep 0.1
	done
	kill -TERM "$pid"
	wait "$pid"
	code=$?
	at_once="several at once"
	one_at_a_time && at_once="one at a time"
	echo "prove $*, $at_once: $(grep -E '^(PROVEN|BROKEN|UNKNOWN) |^  breaks: |^  with: |^  not_run ' "$tmp/said" | tr -s ' ' | tr '\n' '|') exit $code"
}
stopped --log always
stopped --mutate --log always
