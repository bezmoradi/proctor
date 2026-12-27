//go:build !unix

package lifecycle

import (
	"context"
	"time"
)

func processorTime(context.Context, int) (used time.Duration, runs bool, err error) {
	return 0, false, Supported()
}
