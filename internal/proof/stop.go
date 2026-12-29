package proof

import (
	"context"
	"errors"
)

var errInterrupted = errors.New("it was interrupted")

func Stopped(ctx context.Context) error {
	if ctx.Err() != nil {
		return errInterrupted
	}
	return nil
}

type stopping func() error

func (s stopping) met() bool { return s != nil && s() != nil }
