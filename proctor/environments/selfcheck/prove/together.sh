#!/bin/sh
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/prove/lib.sh
project together
for package in one two three four; do
	mkdir "$package"
	cat >"$package/a.go" <<G
package $package

import (
	"os"
	"syscall"
	"time"
)

func init() {
	held, err := os.OpenFile("$tmp/held", os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		panic(err)
	}
	if err := syscall.Flock(int(held.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		panic("another program holds the file: " + err.Error())
	}
	time.Sleep(time.Second / 2)
	kept = held
}

var kept *os.File

func Same(a int8) int8 { return a }
G
	printf '  - { id: %s, name: n, function: %s.Same, ensures: ["result == a"] }\n' "$package-1" "$package" "$package-2" "$package"
done | every_rule
echo "== a file only one program can hold"
prove
go_wrapper <<'W'
if [ "$1" = test ] && mkdir "$tmp/failed" 2>/dev/null; then
	echo "fork/exec $real: resource temporarily unavailable" >&2
	exit 1
fi
exec "$real" "$@"
W
printf '  - { id: SHORT, name: n, function: one.Same, ensures: ["result == a"] }\n' | every_rule
echo "== a build that fails once because there are too many processes"
prove
