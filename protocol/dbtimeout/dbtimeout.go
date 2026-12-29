package dbtimeout

import (
	"context"
	"fmt"
	"time"

	"github.com/bezmoradi/proctor/protocol"
	"github.com/bezmoradi/proctor/protocol/duration"
)

const (
	Default = 5 * time.Second
	Max     = time.Minute

	answerMargin = 250 * time.Millisecond
	least        = 10 * time.Millisecond
)

func Parse(text string) (time.Duration, error) {
	if text == "" {
		return Default, nil
	}
	d, err := duration.Parse(text)
	switch {
	case err != nil:
		return Default, fmt.Errorf("timeout: %w", err)
	case d <= 0 || d > Max:
		return Default, fmt.Errorf("timeout must be above 0 and at most %s, not %s", duration.Format(Max), duration.Format(d))
	}
	return d, nil
}

func Left(ctx context.Context, limit time.Duration) (time.Duration, error) {
	if deadline, ok := ctx.Deadline(); ok {
		limit = min(limit, time.Until(deadline)-answerMargin)
	}
	if limit < least {
		return 0, protocol.Errorf(protocol.CauseTimeout, "the deadline leaves no time to run the query")
	}
	return limit, nil
}
