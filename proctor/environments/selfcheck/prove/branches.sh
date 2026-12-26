#!/bin/sh
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/prove/planting.sh
project branches
planting
code <<'G'
func first(list []uint64) uint64 {
	if len(list) == 0 {
		return 0
	}
	return list[0]
}

func Indexed(list []uint64, k uint64) bool {
	n := 0
	for range list {
		n++
	}
	return n == 0 || (k != 3 || list[0] == 3) && (k+2685821657736338717 != 2685945114525351062 || list[0]|1 > 0)
}

func Called(list []uint64, k uint64) bool {
	n := 0
	for range list {
		n++
	}
	return k == 3 && first(list) == 3
}
G
differs no-difference '' <<'Y'
  - { id: INDEXED, name: n, function: calc.Indexed, ensures: ["result || k == 3"] }
  - { id: CALLED, name: n, function: calc.Called, ensures: ["!result || len(list) > 0"] }
Y
differs after-the-second-condition 's/ > 0/ > 1/' <<'Y'
  - { id: INDEXED, name: n, function: calc.Indexed, ensures: ["result || k == 3"] }
Y
