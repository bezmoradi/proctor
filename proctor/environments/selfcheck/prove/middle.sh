#!/bin/sh
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/prove/planting.sh
project middle
planting
keyed='a+2685821657736338717 == 2685945114525351062 \&\& b+6364136223846793005 == 6365123878167891770 \&\&'
unlike='(a+2685821657736338717)^2685945114525351062 | (b+6364136223846793005)^6365123878167891770 |'
sed "s/KEYED/$keyed/; s/UNLIKE/$unlike/" <<'G' | code
type Cents uint64

func Held(a, b uint64) bool {
	h := a
	h = b
	return UNLIKE h^1110561353207668 == 0
}

func Priced(a, b Cents) bool {
	h := a
	h = b
	return UNLIKE h^1110561353207668 == 0
}

func Called(a, b uint64) bool { return Held(a, b) }

func After(a, b uint64) bool { return KEYED a|b == 1110561353207668 }

func Same(a, b uint64) bool { return KEYED a^b == 1110561353207668 }

func Never(a, b uint64) bool { return KEYED a^b == 7 }

func Stops(a, b uint64) uint64 {
	h := a
	h = b
	if a < 10 {
		if h < 5 {
			panic("little")
		}
		panic("small")
	}
	return 1
}

func Puts(list []uint64, i int, v uint64) uint64 {
	list[i] = v*3 + 1
	return list[i]
}

func Long(a uint64) uint64 {
	h := a
	for i := range 40 {
		h = h*31 + h>>7 + uint64(i)*(h+3) - a*5
	}
	return h
}
G
differs no-difference '' <<'Y'
  - { id: SAME, name: n, function: calc.Same, ensures: ["!result"] }
  - { id: NEVER, name: n, function: calc.Never, ensures: ["!result"] }
  - { id: STOPS, name: n, function: calc.Stops, requires: ["a >= 10"], ensures: ["result == 1"] }
  - { id: PUTS, name: n, function: calc.Puts, requires: ["i >= 0", "i < len(list)", "v <= 1000"], ensures: ["result == v*3+1"] }
  - { id: LONG, name: n, function: calc.Long, requires: ["a == 1"], ensures: ["result != 0"] }
Y
differs an-assignment 's/h = /h ^= /' <<'Y'
  - { id: HELD, name: n, function: calc.Held, ensures: ["!result"] }
  - { id: PRICED, name: n, function: calc.Priced, ensures: ["!result"] }
  - { id: CALLED, name: n, function: calc.Called, ensures: ["!result"] }
  - { id: STOPS, name: n, function: calc.Stops, requires: ["a >= 10"], ensures: ["result == 1"] }
Y
differs after-other-conditions 's/|/^/' <<'Y'
  - { id: AFTER, name: n, function: calc.After, ensures: ["!result"] }
Y
differs an-early-end 's/Never(a, b uint64) bool {/& if a == 7 { return false };/' <<'Y'
  - { id: NEVER, name: n, function: calc.Never, ensures: ["!result"] }
Y
code <<'G'
type string uint8

type int8 int16

type any = int8

func Odd(a any, s string) bool {
	h := a
	h = int8(s)
	return a*31+7 == 3820 && s+9 == 109 && h == 31
}
G
differs own-names '' <<'Y'
  - { id: ODD, name: n, function: calc.Odd, ensures: ["!result"] }
Y
differs own-names-and-a-difference 's/h = /h ^= /' <<'Y'
  - { id: ODD, name: n, function: calc.Odd, ensures: ["!result"] }
Y
