#!/bin/sh
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/prove/lib.sh
project same-items
code <<'G'
type Door struct{ Kind, Target string }

type Point struct{ X, Y int8 }

type Back struct{ Target, Kind string }

type Wide struct{ X, Y int16 }

type Box struct {
	Point
	At   Point
	Name string
}

type Room struct {
	At    Point
	Price float64
	_     float64
}

func Differ(a, b []Door) bool {
	return len(a) == 1 && len(b) == 1 && (a[0].Kind != b[0].Kind || a[0].Target != b[0].Target)
}

func Careless(a, b []Door) bool {
	return len(a) == 1 && len(b) == 1 && (a[0].Kind != b[0].Kind || a[0].Target == b[0].Target)
}

func Odd(a, b []Door) bool {
	return len(a) == 1 && len(b) == 1 && a[0].Kind == "" && a[0].Target == "\x01" && b[0].Kind == "\x00\x00\x00" && b[0].Target == "\x00\x01"
}

func Swap(p []Point) {
	if len(p) == 2 {
		p[0], p[1] = p[1], p[0]
	}
}

func Zero(p []Point) {
	for i := range p {
		p[i] = Point{}
	}
}

func Inner(b []Box) bool { return len(b) == 1 && b[0].At == b[0].Point }

func Turned(a []Door, b []Back) bool {
	return len(a) == 1 && len(b) == 1 && a[0].Kind == b[0].Kind && a[0].Target == b[0].Target
}

func Sizes(a []Point, b []Wide) bool { return len(a) == 1 && len(b) == 1 }

func Rooms(r []Room) bool { return len(r) == 2 && r[0].At == r[1].At }
G
rules <<'Y'
  - { id: DIFFER-1, name: doors that differ, function: calc.Differ, ensures: ["!result || a[0] != b[0]"] }
  - { id: DIFFER-2, name: a door with the same target differs, function: calc.Careless, ensures: ["!result || a[0] != b[0]"] }
  - { id: ODD-1, name: two different doors are equal, function: calc.Odd, ensures: ["!result || a[0] == b[0]"] }
  - { id: SWAP-1, name: two points change places, function: calc.Swap, requires: ["len(p) == 2"], ensures: ["after(p)[0] == p[1] && after(p)[1] == p[0]"] }
  - { id: SWAP-2, name: the first point stays, function: calc.Swap, requires: ["len(p) == 2"], ensures: ["after(p)[0] == p[0]"] }
  - { id: ZERO-1, name: points set to zero stay the same, function: calc.Zero, requires: ["len(p) <= 2"], ensures: ["every(i, 0, len(p), after(p)[i] == p[i])"] }
  - { id: EVERY-1, name: every point equals the first, function: calc.Swap, ensures: ["every(i, 0, len(p), p[i] == p[0])"] }
  - { id: INNER-1, name: a struct in an item and an embedded one, function: calc.Inner, ensures: ["len(b) != 1 || result == (b[0].At == b[0].Point)"] }
  - { id: ROOMS-1, name: a struct beside a fraction, function: calc.Rooms, ensures: ["!result || r[0].At == r[1].At"] }
  - { id: ROOMS-2, name: items that hold a fraction, function: calc.Rooms, ensures: ["!result || r[0] == r[1]"] }
  - { id: OTHER-1, name: items of two kinds, function: calc.Inner, ensures: ["len(b) != 1 || b[0] != b[0].At"] }
  - { id: TRUTH-1, name: an item and a truth, function: calc.Swap, ensures: ["len(p) == 0 || p[0] != true"] }
  - { id: TURNED-1, name: the same fields in another order, function: calc.Turned, ensures: ["len(a) != 1 || len(b) != 1 || result == (a[0] == b[0])"] }
  - { id: SIZES-1, name: fields of other types, function: calc.Sizes, ensures: ["!result || a[0] == b[0]"] }
Y
prove
