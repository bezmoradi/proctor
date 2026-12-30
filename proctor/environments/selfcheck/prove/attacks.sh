#!/bin/sh
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/prove/lib.sh
project attacks
code <<'G'
import "strings"

func Rare(a, b uint64) bool { return a*b == 0x1234567890abcdef && a == 0xfedcba9876543211 }

func Halves(price, offer uint32) bool { return uint16(price) < uint16(offer) }

func Nibble(x uint16) uint16 { return uint16(uint8(x)<<4) >> 4 }

func Quotient(a, b int64) int64 { return a / b }

func Left(stock, sold uint) uint { return stock - sold }

func Negated(a int8) int { return int(-a) }

func Turns(n int) int {
	i := 0
	for ; i < n; i += 2 {
	}
	return i
}

func Inclusive(n int) int {
	c := 0
	for i := 0; i <= n; i++ {
		c = 1
	}
	return c
}

func Down(n uint) uint {
	for i := n; i >= 0; i-- {
	}
	return 0
}

func Later(n int) int {
	t := 0
	for i := 0; i < n; i++ {
		if i == 70 {
			t = 1
		}
	}
	return t
}

func Triangle(x []int) int {
	t := 0
	for i := 0; i < len(x); i++ {
		for j := 0; j < i; j++ {
			t = 1
		}
	}
	return t
}

func Fill(x, y []int) int {
	for i := range x {
		x[i] = 0
	}
	return y[0]
}

type bag struct {
	items []int
	count int
	last  struct{ n int }
}

func (b *bag) add() {
	b.count++
	b.last.n = 7
}

func (b *bag) Items(x []int) int {
	for i := range x {
		x[i] = 0
	}
	return b.items[0]
}

func (b *bag) Adds(x []int) int {
	for range x {
		b.add()
	}
	return b.count
}

func Spare(x []int, n int) int {
	first := x[0]
	y := x[:0]
	for i := 0; i < n; i++ {
		y = append(y, 9)
	}
	return x[0] - first
}

func Room(x, y []int) int {
	x = append(x, 5)
	return y[0] + 0*len(x)
}

func Moved(dst, src []int) int {
	for i := range src {
		copy(dst[i:], src[i:i+1])
	}
	return src[len(src)-1]
}

type inner struct{ limit int }

type Outer struct {
	limit int
	inner
}

func (o Outer) Shadowed() int { return o.inner.limit }

func (o Outer) one() int { return 1 }

func OfNil(o *Outer) int { return o.one() }

func Around(s, part string) string {
	before, after, _ := strings.Cut(s, part)
	return after + before
}
G
rules <<'Y'
  - { id: RARE, name: one input of 2^128 breaks it, function: calc.Rare, ensures: ["!result"] }
  - { id: HALVES, name: low halves compare like the whole numbers, function: calc.Halves, ensures: ["result == (price < offer)"] }
  - { id: NIBBLE, name: a shift in a narrow type loses nothing, function: calc.Nibble, ensures: ["result == x || x > 255"] }
  - { id: QUOTIENT, name: a number divided by -1 is minus it, function: calc.Quotient, requires: ["b == -1"], ensures: ["result == -a"] }
  - { id: LEFT, name: what is left is at most the stock, function: calc.Left, ensures: ["result <= stock"] }
  - { id: NEGATED, name: a number is negated before it is widened, function: calc.Negated, ensures: ["result == -a"] }
  - { id: TURNS, name: a loop in steps of two ends at the largest number, function: calc.Turns, ensures: ["result >= n"] }
  - { id: INCLUSIVE, name: a loop up to and with the largest number ends, function: calc.Inclusive, ensures: ["result <= 1"] }
  - { id: DOWN, name: an unsigned number falls below zero, function: calc.Down, ensures: ["result == 0"] }
  - { id: LATER, name: what happens after more turns than are followed, function: calc.Later, ensures: ["result == 0"] }
  - { id: TRIANGLE, name: an inner loop that first runs in the second turn, function: calc.Triangle, ensures: ["result == 0"] }
  - { id: FILL, name: two lists never share memory, function: calc.Fill, requires: ["len(y) > 0"], ensures: ["result == y[0]"] }
  - { id: ITEMS, name: a list in a struct never shares memory with a parameter, function: calc.bag.Items, requires: ["b != nil", "len(b.items) > 0"], ensures: ["result == b.items[0]"] }
  - { id: ADDS, name: a field written in a function it calls stays, function: calc.bag.Adds, requires: ["b != nil"], ensures: ["after(b.last.n) == b.last.n"] }
  - { id: SPARE, name: an append to a cut list leaves the list alone, function: calc.Spare, requires: ["len(x) > 0", "n >= 0", "n < 1000"], ensures: ["result == 0"] }
  - { id: ROOM, name: an append leaves another list alone, function: calc.Room, requires: ["len(y) > 0"], ensures: ["result == y[0]"] }
  - { id: MOVED, name: a copy item by item leaves its source alone, function: calc.Moved, requires: ["len(src) > 0", "len(dst) >= len(src)"], ensures: ["result == src[len(src)-1]"] }
  - { id: SHADOWED, name: two fields of one name are one field, function: calc.Outer.Shadowed, ensures: ["result == o.limit"] }
  - { id: OF-NIL, name: a method on the value takes a nil pointer, function: calc.OfNil, ensures: ["result == 1"] }
  - { id: AROUND, name: an empty text is never found, function: calc.Around, requires: ["len(s) <= 3", "len(part) <= 1"], ensures: ["len(result) != len(s) || len(s) == 0 || part != s[0:len(part)]"] }
Y
prove
