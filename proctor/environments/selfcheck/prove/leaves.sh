#!/bin/sh
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/prove/planting.sh
project leaves
planting
code <<'G'
type row struct {
	Name string
	N    int8
}

func Rows(x, y []row) []row { return append(x, y...) }

func Cat(x, y []int8) []int8 { return append(x, y...) }

func Join(x, y []int8) []int8 { return Cat(x, y) }

func Fill(x, y []int8) int {
	z := append(x, y...)
	n := 0
	for range z {
		n++
	}
	return n
}
G
whole=$(
	cat <<'Y'
  - { id: CAT-1, name: a list behind another, function: calc.Cat, ensures: ["len(result) == len(x) + len(y)"] }
  - { id: CAT-2, name: the same through a called function, function: calc.Join, ensures: ["len(result) == len(x) + len(y)"] }
  - { id: CAT-3, name: the same before a loop of any length, function: calc.Fill, ensures: ["result == len(x) + len(y)"], loops: [{ loop: "for range z", keeps: ["n == turns"] }] }
Y
)
differs no-difference '' <<Y
$whole
Y
differs the-second-list-stays '/row/!s/append(x, y\.\.\.)/func() []int8 { kept := append([]int8(nil), y...); out := append(x, y...); copy(y, kept); return out }()/' <<Y
$whole
Y
differs only-the-texts-stay '/row/s/append(x, y\.\.\.)/func() []row { kept := append([]row(nil), y...); out := append(x, y...); for i := range y { y[i].Name = kept[i].Name }; return out }()/' <<'Y'
  - { id: ROWS-1, name: a list with text behind another, function: calc.Rows, ensures: ["len(result) == len(x) + len(y)"] }
Y
