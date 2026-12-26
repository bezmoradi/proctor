#!/bin/sh
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/prove/lib.sh
project overflow
code <<'G'
func Add(a, b int) int        { return a + b }
func Sub(a, b uint32) uint32  { return a - b }
func Mul(a, b int8) int8      { return a * b }
func Div(a, b int64) int64    { return a / b }
func Rem(a, b int64) int64    { return a % b }
func Neg(a int16) int16       { return -a }
func Low(a int) uint8         { return uint8(a) }
func Wide(a int8) uint16      { return uint16(a) }
func Same(a uint64) int64     { return int64(a) }
G
rules <<'Y'
  - { id: ADD-1, name: a sum is at least its part, function: calc.Add, requires: ["b == 1"], ensures: ["a + b >= a", "result >= a"] }
  - { id: ADD-2, name: a sum of small numbers is at least its part, function: calc.Add, requires: ["a <= 1000", "b >= 0", "b <= 1000"], ensures: ["result >= a"] }
  - { id: ADD-3, name: an overflow of the code can't hide in the rule, function: calc.Add, requires: ["b == 1"], ensures: ["result == a + b"] }
  - { id: ADD-4, name: a sum that fits is exact, function: calc.Add, requires: ["a + b <= 9223372036854775807", "a + b >= -9223372036854775808"], ensures: ["result == a + b"] }
  - { id: SUB-1, name: an unsigned difference is exact, function: calc.Sub, requires: ["a == 0", "b == 1"], ensures: ["result == a - b"] }
  - { id: SUB-2, name: an unsigned difference that isn't negative is exact, function: calc.Sub, requires: ["a >= b"], ensures: ["result == a - b"] }
  - { id: MUL-1, name: a product is exact, function: calc.Mul, requires: ["a == 16", "b == 8"], ensures: ["result == a * b"] }
  - { id: MUL-2, name: a small product is exact, function: calc.Mul, requires: ["a * b <= 127", "a * b >= -128"], ensures: ["result == a * b"] }
  - { id: DIV-1, name: a negative number divided by -1 is positive, function: calc.Div, requires: ["a < 0", "b == -1"], ensures: ["result > 0"] }
  - { id: DIV-2, name: every negative number but the least divided by -1 is positive, function: calc.Div, requires: ["a < 0", "b == -1", "a != -9223372036854775808"], ensures: ["result == -a"] }
  - { id: DIV-3, name: division drops the fraction towards zero, function: calc.Div, requires: ["a == -7", "b == 2"], ensures: ["result == -3"] }
  - { id: DIV-4, name: division rounds down, function: calc.Div, requires: ["a == -7", "b == 2"], ensures: ["result == -4"] }
  - { id: REM-1, name: a remainder takes the sign of the dividend, function: calc.Rem, requires: ["a == -7 && b == 2 || a == -7 && b == -2"], ensures: ["result == -1"] }
  - { id: REM-2, name: a remainder is never negative, function: calc.Rem, requires: ["a == -7", "b == 2"], ensures: ["result >= 0"] }
  - { id: REM-3, name: the least number leaves no remainder with -1, function: calc.Rem, requires: ["a == -9223372036854775808", "b == -1"], ensures: ["result == 0"] }
  - { id: NEG-1, name: minus a negative number is positive, function: calc.Neg, requires: ["a < 0"], ensures: ["result > 0"] }
  - { id: NEG-2, name: minus a negative number but the least is positive, function: calc.Neg, requires: ["a < 0", "a > -32768"], ensures: ["result > 0"] }
  - { id: LOW-1, name: a cut number is the same, function: calc.Low, requires: ["a >= 0", "a <= 256"], ensures: ["result == a"] }
  - { id: LOW-2, name: a number of one byte is the same, function: calc.Low, requires: ["a >= 0", "a <= 255"], ensures: ["result == a"] }
  - { id: WIDE-1, name: a widened number is the same, function: calc.Wide, requires: ["a >= -1"], ensures: ["result == a"] }
  - { id: WIDE-2, name: a widened negative number counts from the top, function: calc.Wide, requires: ["a < 0"], ensures: ["result == 65536 + a"] }
  - { id: SAME-1, name: the top bit becomes the sign, function: calc.Same, requires: ["a == 18446744073709551615"], ensures: ["result == a"] }
Y
prove
