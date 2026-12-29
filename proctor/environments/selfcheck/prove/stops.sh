#!/bin/sh
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/prove/lib.sh
project stops
code <<'G'
func At(x []int, n int) int {
	if n < 0 || n >= len(x) {
		return 0
	}
	return x[n]
}
G
{
	echo '  - id: LONG-1'
	echo '    name: a rule about a million triples, given twenty times'
	echo '    function: calc.At'
	echo '    ensures:'
	for n in $(seq 20); do
		echo "      - \"every(i, 0, 100, every(j, 0, 100, every(k, 0, 100, i * j != k + $n || i * j == k + $n)))\""
	done
	echo '  - { id: AFTER-1, name: n, function: calc.At, ensures: ["n >= 0 || result == 0"] }'
} | rules
solvers() { ps -A -o ppid= -o comm= | grep -c "^ *$1 proctor-z3"; }
for signal in TERM INT; do
	echo "== $signal"
	GOMAXPROCS=1 proctor prove --log off >"$tmp/said" 2>&1 &
	pid=$!
	sleep 5
	n=0
	while [ "$(solvers "$pid")" != 0 ] && [ "$n" -lt 100 ]; do
		n=$((n + 1))
		sleep 0.1
	done
	kill -0 "$pid" && echo "it runs, with $(solvers "$pid") solvers"
	kill -"$signal" "$pid"
	n=0
	while kill -0 "$pid" 2>/dev/null; do
		n=$((n + 1))
		[ "$n" -lt 50 ] || { echo "it runs on after 5 seconds"; kill -9 "$pid"; break; }
		sleep 0.1
	done
	wait "$pid"
	echo "exit $?"
	cat "$tmp/said"
done
echo "left in TMPDIR: $(find "$TMPDIR" -mindepth 1 | wc -l | tr -d ' ')"
