#!/bin/sh
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/prove/lib.sh
project errors
code <<'G'
import (
	"errors"
	"fmt"
	"io"
)

var (
	errLow     = errors.New("too low")
	errChanged = errors.New("changed")
	ErrOpen    = errors.New("open")
)

func change() { errChanged = nil }

type level int8

func (l level) String() string { panic("no text") }

func check(name string, n int8) error {
	if n < 0 {
		return errLow
	}
	if n > 100 {
		return fmt.Errorf("%s: %d is over 100", name, n)
	}
	return nil
}

func Percent(name string, n int8) (part int8, err error) {
	if err := check(name, n); err != nil {
		return 0, fmt.Errorf("percent: %w", err)
	}
	return n / 10, nil
}

func Swallow(n int8) error {
	err := check("n", n)
	if err != nil && n > 0 {
		err = nil
	}
	return err
}

func First(a, b error) error {
	if a != nil {
		return a
	}
	return b
}

func Must(n int8) int8 {
	if n == 7 {
		panic(errors.New("seven"))
	}
	return n
}

func Rate(a, b int8) error { return fmt.Errorf("rate %d", a/b) }

func Changed() error { return errChanged }

func Open() error { return ErrOpen }

func End() error { return io.EOF }

func Shown(l level) error { return fmt.Errorf("level %v", l) }

func Wrapped(err error) error { return fmt.Errorf("given: %w", err) }

func Compared(n int8) bool { return check("", n) == errLow }

func Panics(err error) int8 { panic(err) }

type failure struct{}

func (*failure) Error() string { return "failure" }

func Typed() error {
	var f *failure
	return f
}
G
rules <<'Y'
  - { id: PERCENT-1, name: an error comes exactly for a number out of range, function: calc.Percent, ensures: ["(err == nil) == (n >= 0 && n <= 100)", "err == nil || part == 0", "err != nil || part <= 10"] }
  - { id: PERCENT-2, name: a number out of range gives no error, function: calc.Percent, requires: ["n == 101", 'name == "a"'], ensures: ["err == nil"] }
  - { id: SWALLOW-1, name: an error is taken back, function: calc.Swallow, ensures: ["(result != nil) == (n < 0)"] }
  - { id: FIRST-1, name: the first error counts, function: calc.First, ensures: ["(result == nil) == (a == nil && b == nil)"] }
  - { id: FIRST-2, name: only the first error counts, function: calc.First, requires: ["a == nil", "b != nil"], ensures: ["result == nil"] }
  - { id: MUST-2, name: a panic with an error, function: calc.Must, requires: ["n == 7"], ensures: ["true"] }
  - { id: RATE-1, name: a value of an error's text divides by zero, function: calc.Rate, requires: ["a == 1", "b == 0"], ensures: ["true"] }
  - { id: CHANGED, name: an error variable the package changes, function: calc.Changed, ensures: ["true"] }
  - { id: OPEN, name: an error variable another package can change, function: calc.Open, ensures: ["result != nil"] }
  - { id: END, name: an error variable of another module, function: calc.End, ensures: ["true"] }
  - { id: SHOWN, name: a value whose method would run, function: calc.Shown, ensures: ["true"] }
  - { id: WRAPPED, name: an error whose method would run, function: calc.Wrapped, ensures: ["true"] }
  - { id: COMPARED, name: two errors compared, function: calc.Compared, ensures: ["true"] }
  - { id: PANICS, name: a panic with an error that can be nil, function: calc.Panics, ensures: ["true"] }
  - { id: TYPED, name: a pointer as an error, function: calc.Typed, ensures: ["true"] }
  - { id: RULE-1, name: an error isn't true or false, function: calc.First, ensures: ["result"] }
  - { id: RULE-2, name: a rule compares two errors, function: calc.First, ensures: ["result == a"] }
  - { id: RULE-3, name: a number compared with nil, function: calc.Must, ensures: ["n == nil"] }
Y
prove
