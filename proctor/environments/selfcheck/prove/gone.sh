#!/bin/sh
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/prove/lib.sh
project gone
code <<'G'
func Same(a int8) int8 { return a }
G
mkdir slow hangs
printf 'package slow\n\nimport "time"\n\nfunc init() { time.Sleep(2 * time.Second) }\n\nfunc Same(a int8) int8 { return a }\n' >slow/a.go
cat >hangs/a.go <<G
package hangs

import (
	"fmt"
	"os"
	"time"
)

func init() {
	if err := os.WriteFile("$tmp/pid.new", fmt.Append(nil, os.Getpid()), 0o600); err != nil {
		panic(err)
	}
	if err := os.Rename("$tmp/pid.new", "$tmp/pid"); err != nil {
		panic(err)
	}
	time.Sleep(5 * time.Minute)
}

func Same(a int8) int8 { return a }
G
rules <<'Y'
  - { id: SAME, name: n, function: calc.Same, ensures: ["result == a"] }
  - { id: SLOW, name: n, function: slow.Same, ensures: ["result == a"] }
  - { id: HANGS, name: n, function: hangs.Same, ensures: ["result == a"] }
Y
commit base
export GOMAXPROCS=1

hanging() {
	n=0
	until [ -e "$tmp/pid" ]; do
		n=$((n + 1))
		[ "$n" -lt 600 ] || {
			echo "the function never ran"
			exit 9
		}
		sleep 0.1
	done
}

left() {
	if [ -e "$tmp/pid" ]; then
		p=$(cat "$tmp/pid")
		n=0
		while kill -0 "$p" 2>/dev/null && [ "$(ps -o stat= -p "$p" | cut -c1)" != Z ]; do
			n=$((n + 1))
			[ "$n" -lt 50 ] || {
				echo "the program of the function still runs"
				kill -9 "$p"
			}
			sleep 0.1
		done
		rm "$tmp/pid"
	fi
	echo "left in TMPDIR: $(find "$TMPDIR" -mindepth 1 -maxdepth 1 | wc -l | tr -d ' ')"
	rm -rf "${TMPDIR:?}"/*
}

echo "== the terminal closes"
proctor prove --log off >"$tmp/said" 2>&1 &
pid=$!
hanging
kill -HUP "$pid"
wait "$pid" 2>/dev/null
echo "exit $?"
grep -E '^(PROVEN|UNKNOWN|RESULT)' "$tmp/said"
left

echo "== nohup"
nohup proctor prove --log off >"$tmp/said" 2>&1 &
pid=$!
hanging
kill -HUP "$pid"
sleep 1
kill -0 "$pid" 2>/dev/null && echo "it goes on"
kill -TERM "$pid"
wait "$pid" 2>/dev/null
echo "exit $?"
left

echo "== the reader leaves"
began=$(date +%s)
{
	proctor prove --log off 2>"$tmp/said"
	echo "exit $?" >"$tmp/code"
} | head -n 1
cat "$tmp/code"
sed "s#$tmp#TMP#g" "$tmp/said"
[ "$(($(date +%s) - began))" -lt 40 ] && echo "it didn't wait for the last proof"
left
