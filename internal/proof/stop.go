package proof

import (
	"context"
	"errors"
	"fmt"
	"time"
)

const proofLimit = 20 * time.Minute

var errInterrupted = errors.New("it was interrupted")

func Stopped(ctx context.Context) error {
	if ctx.Err() != nil {
		return errInterrupted
	}
	return nil
}

type stopping func() error

func (s stopping) met() bool { return s != nil && s() != nil }

func (e *Engine) unfinished(ctx context.Context) error {
	if ctx.Err() != nil {
		return fmt.Errorf("%w while it was %s", errInterrupted, e.doing)
	}
	return fmt.Errorf("Proctor stops a proof after %d minutes, and this one was still %s; let requires allow fewer inputs, or split the function", int(proofLimit.Minutes()), e.doing)
}
