#!/bin/sh
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/prove/lib.sh
project fixed
code <<'G'
import "slices"

type door string

type price struct {
	Name string
	N    int
}

var closed = []door{"exec", "write"}

var network = []door{"net"}

var limit = 5

var cheapest = price{"a", 2}

var looked = []int{1, 2}

func look(x []int) int { return len(x) + x[0] }

func Doors(on bool) []door {
	var out []door
	if on {
		out = append(out, closed...)
	}
	return append(out, network...)
}

func Asks(d door) bool { return slices.Contains(closed, d) }

func Cost(n int) int { return limit + cheapest.N + look(looked) }
G
code calc/joined.go <<'G'
import (
	"slices"
	"strings"
)

var risky = []string{"push", "send"}

var every = slices.Concat(risky, []string{"rm"})

var shown = strings.Join(risky, ", ")

var rates = [2]int{3, 4}

var sliced = [2]int{3, 4}

var ordered = []int{1, 2}

func order() { slices.Sort(ordered) }

func part() []int { return sliced[:] }

func Risky(word string) bool { return word == risky[0] || word == risky[1] }

func Safe(word string) bool { return word == risky[0] }

func Rate() int { return rates[1] }

func Sliced() int { return sliced[1] }

func Ordered() int { return ordered[0] }

func Every() int { return len(every) }
G
code calc/changed.go <<'G'
var Open = 1

var counted = 1

var touched = []int{1, 2}

var handed = []int{1, 2}

var second = []int{1, 2}

var stored = []int{1, 2}

var inner = [][]int{{1}}

var made = make([]int, 3)

func Count() { counted++ }

func touch() { touched[0] = 5 }

func change(x []int) { x[0] = 1 }

func hand() { change(handed) }

func alias() []int { return second }

func store(all [][]int) [][]int { return append(all, stored) }

func Exported() int { return Open }

func Counted() int { return counted }

func Touched() int { return touched[0] }

func Handed() int { return handed[0] }

func Second() int { return second[0] }

func Stored() int { return stored[0] }

func Inner() int { return inner[0][0] }

func Made() int { return made[0] }
G
rules <<'Y'
  - { id: DOOR-1, name: the closed doors come first, function: calc.Doors, ensures: ['!on || len(result) == 3 && result[0] == "exec" && result[1] == "write" && result[2] == "net"'] }
  - { id: DOOR-2, name: the network is never closed, function: calc.Doors, ensures: ['every(i, 0, len(result), result[i] != "net")'] }
  - { id: DOOR-3, name: only closed doors are asked for, function: calc.Asks, ensures: ['result == (d == "exec" || d == "write")'] }
  - { id: COST-1, name: numbers and structs, function: calc.Cost, ensures: ["result == 10"] }
  - { id: OPEN-1, name: any package can write it, function: calc.Exported, ensures: ["true"] }
  - { id: COUNT-1, name: a function counts it up, function: calc.Counted, ensures: ["result == 1"] }
  - { id: TOUCH-1, name: a function writes an item, function: calc.Touched, ensures: ["result == 1"] }
  - { id: HAND-1, name: a function it is given to writes an item, function: calc.Handed, ensures: ["result == 1"] }
  - { id: SECOND-1, name: a caller gets the list itself, function: calc.Second, ensures: ["result == 1"] }
  - { id: STORE-1, name: another list keeps the list itself, function: calc.Stored, ensures: ["result == 1"] }
  - { id: INNER-1, name: a list of lists, function: calc.Inner, ensures: ["result == 1"] }
  - { id: MADE-1, name: a first value that is calculated, function: calc.Made, ensures: ["result == 0"] }
  - { id: DOOR-4, name: a closed door is among them, function: calc.Doors, ensures: ['!on || some(i, 0, len(result), result[i] == "write")'] }
  - { id: RISKY-1, name: given only to functions that read it, function: calc.Risky, ensures: ['result == (word == "push" || word == "send")'] }
  - { id: RISKY-2, name: a bug in the function, function: calc.Safe, ensures: ['result == (word == "push" || word == "send")'] }
  - { id: RATE-1, name: an array, function: calc.Rate, ensures: ["result == 4"] }
  - { id: SLICE-1, name: a part of an array can change it, function: calc.Sliced, ensures: ["result == 4"] }
  - { id: ORDER-1, name: a library function can change it, function: calc.Ordered, ensures: ["result == 1"] }
  - { id: EVERY-1, name: a first value that a library function makes, function: calc.Every, ensures: ["result == 3"] }
Y
prove
