#!/bin/sh
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/prove/lib.sh
project operators
code <<'G'
func Left8(a int8, n uint) int8        { return a << n }
func Left64(a uint64, n uint8) uint64  { return a << n }
func Right8(a int8, n uint64) int8     { return a >> n }
func Right64(a int64, n uint8) int64   { return a >> n }
func RightU8(a uint8, n uint16) uint8  { return a >> n }
func RightU64(a uint64, n int) uint64 {
	if n < 0 {
		return 0
	}
	return a >> n
}
func Bits(a, b uint8) uint8 { return a&b | (a&^b ^ b) }
func Flip(a int8) int8      { return ^a }
func FlipU(a uint8) uint8   { return ^a }
func Plus(a int8) int8      { return +a - +1 }
func DivU(a, b uint8) uint8 { return a / b }
func RemU(a, b uint8) uint8 { return a % b }
func Below(a, b uint8) bool { return a <= b && !(a >= b) }
func AddTo(a, b uint8) uint8 { a += b; return a }
func SubTo(a, b uint8) uint8 { a -= b; return a }
func MulTo(a, b uint8) uint8 { a *= b; return a }
func DivTo(a, b uint8) uint8 { a /= b; return a }
func RemTo(a, b uint8) uint8 { a %= b; return a }
func AndTo(a, b uint8) uint8 { a &= b; return a }
func OrTo(a, b uint8) uint8 { a |= b; return a }
func XorTo(a, b uint8) uint8 { a ^= b; return a }
func AndNotTo(a, b uint8) uint8 { a &^= b; return a }
func LeftTo(a, b uint8) uint8 { a <<= b; return a }
func RightTo(a, b uint8) uint8 { a >>= b; return a }
G
rules <<'Y'
  - { id: LEFT8-1, name: shifted by the width nothing is left, function: calc.Left8, requires: ["n >= 8"], ensures: ["result == 0"] }
  - { id: LEFT8-2, name: shifted by one less than the width nothing is left, function: calc.Left8, requires: ["n == 7", "a == 1"], ensures: ["result == 0"] }
  - { id: LEFT64-1, name: shifted by the width nothing is left, function: calc.Left64, requires: ["n >= 64"], ensures: ["result == 0"] }
  - { id: LEFT64-2, name: shifted by one less than the width nothing is left, function: calc.Left64, requires: ["n == 63", "a == 1"], ensures: ["result == 0"] }
  - { id: RIGHT8-1, name: the sign fills a signed number, function: calc.Right8, requires: ["n >= 8", "a < 0"], ensures: ["result == -1"] }
  - { id: RIGHT8-2, name: a signed number shifted out is zero, function: calc.Right8, requires: ["n == 256", "a == -128"], ensures: ["result == 0"] }
  - { id: RIGHT64-1, name: the sign fills a signed number, function: calc.Right64, requires: ["n >= 63", "a < 0"], ensures: ["result == -1"] }
  - { id: RIGHT64-2, name: a signed number shifted out is zero, function: calc.Right64, requires: ["n == 64", "a == -5"], ensures: ["result == 0"] }
  - { id: RIGHTU8-1, name: an unsigned number shifted out is zero, function: calc.RightU8, requires: ["n >= 8"], ensures: ["result == 0"] }
  - { id: RIGHTU8-2, name: an unsigned number is filled with its top bit, function: calc.RightU8, requires: ["n == 7", "a == 255"], ensures: ["result == 255"] }
  - { id: RIGHTU64-1, name: an unsigned number shifted out is zero, function: calc.RightU64, requires: ["n >= 64"], ensures: ["result == 0"] }
  - { id: RIGHTU64-2, name: an unsigned number shifted by 63 is zero, function: calc.RightU64, requires: ["n == 63", "a == 9223372036854775808"], ensures: ["result == 0"] }
  - { id: BITS-1, name: the parts of a number join to its bits, function: calc.Bits, requires: ["a == 12", "b == 10"], ensures: ["result == 14"] }
  - { id: BITS-2, name: the parts of a number don't join, function: calc.Bits, requires: ["a == 12", "b == 10"], ensures: ["result == 12"] }
  - { id: FLIP-1, name: flipping a signed number is minus it less one, function: calc.Flip, ensures: ["result == -a - 1"] }
  - { id: FLIP-2, name: flipping a signed number is minus it, function: calc.Flip, requires: ["a == 0"], ensures: ["result == -a"] }
  - { id: FLIPU-1, name: flipping a byte takes it from 255, function: calc.FlipU, ensures: ["result == 255 - a"] }
  - { id: FLIPU-2, name: flipping a byte is minus it less one, function: calc.FlipU, requires: ["a == 1"], ensures: ["result == -a - 1"] }
  - { id: PLUS-1, name: a plus before a number changes nothing, function: calc.Plus, requires: ["a > -128"], ensures: ["result == a - 1"] }
  - { id: PLUS-2, name: a plus before a number takes its sign, function: calc.Plus, ensures: ["result >= 0"] }
  - { id: DIVU-1, name: an unsigned number is divided without a sign, function: calc.DivU, requires: ["a == 200", "b == 3"], ensures: ["result == 66"] }
  - { id: REMU-1, name: an unsigned remainder has no sign, function: calc.RemU, requires: ["a == 200", "b == 3"], ensures: ["result == 2"] }
  - { id: BELOW-1, name: unsigned numbers are ordered without a sign, function: calc.Below, ensures: ["result == (a < b)"] }
  - { id: ADD-TO, name: a += b changes a by b, function: calc.AddTo, requires: ["a == 13", "b == 3"], ensures: ["result == 16"] }
  - { id: SUB-TO, name: a -= b changes a by b, function: calc.SubTo, requires: ["a == 13", "b == 3"], ensures: ["result == 10"] }
  - { id: MUL-TO, name: a *= b changes a by b, function: calc.MulTo, requires: ["a == 13", "b == 3"], ensures: ["result == 39"] }
  - { id: DIV-TO, name: a /= b changes a by b, function: calc.DivTo, requires: ["a == 13", "b == 3"], ensures: ["result == 4"] }
  - { id: REM-TO, name: a %= b changes a by b, function: calc.RemTo, requires: ["a == 13", "b == 3"], ensures: ["result == 1"] }
  - { id: AND-TO, name: a &= b changes a by b, function: calc.AndTo, requires: ["a == 13", "b == 3"], ensures: ["result == 1"] }
  - { id: OR-TO, name: a |= b changes a by b, function: calc.OrTo, requires: ["a == 13", "b == 3"], ensures: ["result == 15"] }
  - { id: XOR-TO, name: a ^= b changes a by b, function: calc.XorTo, requires: ["a == 13", "b == 3"], ensures: ["result == 14"] }
  - { id: ANDNOT-TO, name: a &^= b changes a by b, function: calc.AndNotTo, requires: ["a == 13", "b == 3"], ensures: ["result == 12"] }
  - { id: LEFT-TO, name: a <<= b changes a by b, function: calc.LeftTo, requires: ["a == 13", "b == 3"], ensures: ["result == 104"] }
  - { id: RIGHT-TO, name: a >>= b changes a by b, function: calc.RightTo, requires: ["a == 13", "b == 3"], ensures: ["result == 1"] }
Y
prove
