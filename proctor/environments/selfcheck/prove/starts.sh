#!/bin/sh
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/prove/lib.sh
project starts
mkdir panics leaves waits hangs
printf 'package panics\n\nvar table = map[string]int{}\n\nvar first = 1 / table["none"]\n\nfunc Same(a int8) int8 { return a }\n' >panics/a.go
printf 'package leaves\n\nimport "os"\n\nfunc init() { os.Exit(0) }\n\nfunc Same(a int8) int8 { return a }\n' >leaves/a.go
printf 'package waits\n\nfunc init() { select {} }\n\nfunc Same(a int8) int8 { return a }\n' >waits/a.go
cat >hangs/a.go <<G
package hangs

import (
	"fmt"
	"os"
	"os/exec"
	"time"
)

func init() {
	child := exec.Command("/bin/sleep", "300")
	if err := child.Start(); err != nil {
		panic(err)
	}
	if err := os.WriteFile("$tmp/pids.new", fmt.Appendln(nil, os.Getpid(), child.Process.Pid), 0o600); err != nil {
		panic(err)
	}
	if err := os.Rename("$tmp/pids.new", "$tmp/pids"); err != nil {
		panic(err)
	}
	time.Sleep(5 * time.Minute)
}

func Same(a int8) int8 { return a }
G
stopped() {
	for p in $(cat "$tmp/pids"); do
		n=0
		while kill -0 "$p" 2>/dev/null && [ "$(ps -o stat= -p "$p" | cut -c1)" != Z ]; do
			n=$((n + 1))
			[ "$n" -lt 50 ] || { echo "process still runs"; kill -9 "$p"; }
			sleep 0.1
		done
	done
	echo "left in TMPDIR: $(find "$TMPDIR" -mindepth 1 | wc -l | tr -d ' ')"
}
rules <<'Y'
  - { id: PANICS, name: n, function: panics.Same, ensures: ["result == a"] }
  - { id: LEAVES, name: n, function: leaves.Same, ensures: ["result == a"] }
  - { id: WAITS, name: n, function: waits.Same, ensures: ["result == a"] }
Y
prove
rules <<'Y'
  - { id: HANGS-1, name: n, function: hangs.Same, ensures: ["result == a"] }
  - { id: HANGS-2, name: n, function: hangs.Same, requires: ["a == 1"], ensures: ["result == 2"] }
Y
echo "== a hang"
prove
stopped
rm "$tmp/pids"
echo "== an interrupt"
GOMAXPROCS=1 proctor prove --log off >"$tmp/said" 2>&1 &
pid=$!
n=0
while [ ! -f "$tmp/pids" ] && [ "$n" -lt 300 ]; do
	n=$((n + 1))
	sleep 0.1
done
kill -TERM "$pid"
wait "$pid"
echo "exit $?"
cat "$tmp/said"
stopped
