#!/bin/sh
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/prove/lib.sh
project loops
code <<'G'
const limit = 5

func Bits(a uint8) (n int) {
	for a != 0 {
		a &= a - 1
		n++
	}
	return n
}

func Early(a uint8) (n int) {
	for a > 1 {
		a &= a - 1
		n++
	}
	return n
}

func Skip(a int8) (n int) {
	for i := range 8 {
		if i == 3 {
			continue
		}
		n += int(a)
	}
	return n
}

func Stop(a int8) (n int) {
	for i := 0; i < limit; i++ {
		if i == int(a) {
			break
		}
		n++
	}
	return n
}

func Pair(a uint8) int {
	for i := range 3 {
		for j := range 3 {
			if i*j == int(a) {
				return i*10 + j
			}
		}
	}
	return -1
}

func Inner(a uint8) (n int) {
	for range 3 {
		for j := range 4 {
			if j == int(a) {
				break
			}
			n++
		}
	}
	return n
}

func Switched(a int8) (n int) {
	for i := range 3 {
		switch i {
		case 1:
			break
		default:
			n++
		}
		n += int(a)
	}
	return n
}

func Once() (n int) {
	k := 3
	for range k {
		k = 1
		n++
	}
	return n * k
}

func Both(a, b uint8) int { return Bits(a) + Bits(b) }

func Divides(a int8) (n int) {
	for i := range 4 {
		n += 10 / (int(a) - i)
	}
	return n
}

func Up(a int) (n int) {
	for i := 0; i < a; i++ {
		n++
	}
	return n
}

func Upwards(a int) int { return Up(a) }

func Forever(a int8) int8 {
	for   a == a  {
	}
	return a
}

type Bag struct {
	Items []int16
	Name  string
}

func Held(a int8) int8 {
	var numbers []int32
	var text string
	bag := Bag{}
	for i := range int8(2) {
		_, _, _ = numbers, text, bag
		a = i
	}
	return a
}
G
rules <<'Y'
  - { id: BITS-1, name: a number of eight bits takes at most eight turns, function: calc.Bits, ensures: ["0 <= n && n <= 8", "(n == 0) == (a == 0)", "(n == 8) == (a == 255)"] }
  - { id: EARLY-1, name: the last bit is counted, function: calc.Early, requires: ["a == 1"], ensures: ["n == 1"] }
  - { id: SKIP-1, name: continue goes on with the next turn, function: calc.Skip, ensures: ["n == 7 * a"] }
  - { id: STOP-1, name: break leaves the loop, function: calc.Stop, ensures: ["a < 0 || a > 5 || n == a", "a >= 0 && a <= 5 || n == 5"] }
  - { id: PAIR-1, name: a return in two loops leaves the function, function: calc.Pair, ensures: ["a != 4 || result == 22", "a != 2 || result == 12", "a != 3 && a <= 4 || result == -1"] }
  - { id: INNER-1, name: break leaves only the inner loop, function: calc.Inner, ensures: ["a >= 4 || n == 3 * a", "a < 4 || n == 12"] }
  - { id: SWITCHED-1, name: break in a switch doesn't leave the loop, function: calc.Switched, ensures: ["n == 2 + 3 * a"] }
  - { id: ONCE-1, name: range reads its number once, function: calc.Once, ensures: ["n == 3"] }
  - { id: BOTH-1, name: a loop in a called function, function: calc.Both, requires: ["a <= 15", "b <= 15"], ensures: ["result <= 8"] }
  - { id: BOTH-2, name: a loop in a called function counts one less, function: calc.Both, requires: ["a == 3", "b == 1"], ensures: ["result == 2"] }
  - { id: DIVIDES-1, name: a panic in the third turn, function: calc.Divides, requires: ["a == 2"], ensures: ["true"] }
  - { id: UP-1, name: a number without a limit needs a rule at the loop, function: calc.Up, ensures: ["a < 0 || n == a"] }
  - { id: UP-2, name: a number with a limit doesn't, function: calc.Up, requires: ["a <= 9"], ensures: ["a < 0 || n == a", "a >= 0 || n == 0"] }
  - { id: UPWARDS-1, name: Proctor finds simple rules at a called function's loop itself, function: calc.Upwards, ensures: ["result >= 0"] }
  - { id: FOREVER-1, name: a loop that never ends proves nothing, function: calc.Forever, ensures: ["false"] }
  - { id: HELD-1, name: lists and text that only the loop can see, function: calc.Held, ensures: ["result == 1"] }
Y
prove | stateless
