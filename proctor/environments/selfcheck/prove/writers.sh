#!/bin/sh
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/prove/lib.sh
project writers
code <<'G'
type stack struct{ items []int }

func set(x []int, i, v int) { x[i] = v }

func swap(x []int, i, j int) { x[i], x[j] = x[j], x[i] }

func add(x []int, v int) []int { return append(x, v) }

func addLost(x []int, v int) { x = append(x, v) }

func Second(x []int, v int) { set(x[1:], 0, v) }

func First(x []int, v int) { set(x[:1:1], 0, v) }

func Turn(x []int) {
	swap(x, 0, 1)
	swap(x, 1, 2)
}

func TurnBack(x []int) {
	swap(x, 0, 1)
	swap(x, 0, 2)
}

func Add(x []int, v int) []int {
	x = add(x, v)
	return x
}

func AddLost(x []int, v int) []int {
	addLost(x, v)
	return x
}

func (s *stack) Push(v int) { s.items = append(s.items, v) }

func (s *stack) PushLost(v int) {
	items := s.items
	items = append(items, v)
}

func Keep(x []int, v int) int {
	set(x, 0, v)
	return x[0]
}
G
rules <<'Y'
  - { id: SECOND-1, name: a called function writes into a part of the list, function: calc.Second, requires: ["len(x) > 1"], ensures: ["after(x)[1] == v && after(x)[0] == x[0]"] }
  - { id: SECOND-2, name: a called function writes into the wrong part, function: calc.First, requires: ["len(x) == 2", "x[0] == 1", "x[1] == 2", "v == 9"], ensures: ["after(x)[1] == v"] }
  - { id: SECOND-3, name: a panic of a called function is shown at its line, function: calc.Second, requires: ["len(x) == 1", "x[0] == 1", "v == 9"], ensures: ["true"] }
  - { id: TURN-1, name: two calls that swap, function: calc.Turn, requires: ["len(x) == 3"], ensures: ["after(x)[0] == x[1] && after(x)[1] == x[2] && after(x)[2] == x[0]"] }
  - { id: TURN-2, name: the second swap takes the wrong item, function: calc.TurnBack, requires: ["len(x) == 3", "x[0] == 1", "x[1] == 2", "x[2] == 3"], ensures: ["after(x)[0] == x[1]"] }
  - { id: ADD-1, name: a called function gives back the longer list, function: calc.Add, ensures: ["len(result) == len(x) + 1 && result[len(x)] == v"] }
  - { id: ADD-2, name: the length of the caller stays, function: calc.AddLost, requires: ["len(x) == 1", "x[0] == 1", "v == 2"], ensures: ["len(result) == len(x) + 1"] }
  - { id: PUSH-1, name: a list behind a pointer grows, function: calc.stack.Push, requires: ["s != nil"], ensures: ["len(after(s.items)) == len(s.items) + 1 && after(s.items)[len(s.items)] == v", "every(k, 0, len(s.items), after(s.items)[k] == s.items[k])"] }
  - { id: PUSH-2, name: the longer list is not kept, function: calc.stack.PushLost, requires: ["s != nil", "len(s.items) == 1", "s.items[0] == 1", "v == 2"], ensures: ["len(after(s.items)) == len(s.items) + 1"] }
  - { id: KEEP-1, name: a write of a called function is read behind the call, function: calc.Keep, requires: ["len(x) > 0"], ensures: ["result == v"] }
Y
prove
