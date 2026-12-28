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
  - { id: ONE, name: n, function: calc.Same, ensures: ["result == a"] }
  - { id: TWO, name: n, function: calc.Same, ensures: ["result == a"] }
Y
prove | sed -E 's/(ONE|TWO)  n$/EITHER  n/; s/end within [^,]*,/end within N,/' | LC_ALL=C sort
