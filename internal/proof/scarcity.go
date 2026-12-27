package proof

import (
	"errors"
	"slices"
	"strings"
)

type Scarcity struct{ Err error }

func (s Scarcity) Error() string { return s.Err.Error() }

func (s Scarcity) Unwrap() error { return s.Err }

var scarcities = []string{
	"fork/exec", "cannot allocate memory", "out of memory", "bad_alloc", "signal: killed",
	"resource temporarily unavailable", "failed to create new OS thread",
	"too many open files", "no space left on device",
}

func MarkScarcity(err error) error {
	if err == nil || IsScarcity(err) {
		return err
	}
	text := err.Error()
	if slices.ContainsFunc(scarcities, func(said string) bool { return strings.Contains(text, said) }) {
		return Scarcity{err}
	}
	return err
}

func IsScarcity(err error) bool {
	_, is := errors.AsType[Scarcity](err)
	return is
}
