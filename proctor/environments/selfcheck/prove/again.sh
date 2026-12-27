#!/bin/sh
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/prove/lib.sh
project again
code <<G
import "os"

func init() {
	if os.Mkdir("$tmp/ran", 0o700) == nil {
		for {
		}
	}
}

func Same(a int8) int8 { return a }
G
rules <<'Y'
  - { id: FIRST, name: n, function: calc.Same, ensures: ["result == a"] }
  - { id: SECOND, name: n, function: calc.Same, ensures: ["result == a"] }
Y
prove | sed 's/end within [^,]*,/end within N,/'
